package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

func describe(ps []CProc) string {
	var parts []string
	for _, p := range ps {
		s := fmt.Sprintf("pid %d", p.PID)
		if p.Ancestor {
			s += " (ancestor)"
		}
		if p.Why != "" {
			s += ": " + p.Why
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "\n  ")
}

// slotIsDirect says whether ~/.claude links to the account's own directory.
func (e *Env) slotIsDirect(name string) bool {
	h, err := e.home(name)
	if err != nil || h == nil {
		return true
	}
	t, err := os.Readlink(filepath.Join(e.Home, ".claude"))
	return err == nil && strings.EqualFold(filepath.Clean(t), filepath.Clean(h.ConfigDir))
}

func cmdUse(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"stop"}, nil)
	if err != nil || len(p.Pos) != 1 {
		e.errorf("usage: ccma use <account> [--stop]")
		return 2
	}
	target := p.Pos[0]
	in := e.Inputs()
	slot, err := ma.Slot(in)
	if err != nil {
		return e.fail(err)
	}
	if slot.State != ma.SlotManaged || slot.Name == nil {
		e.errorf("error: slot is %s; run `ccma setup <name>` first", slot.State)
		return 1
	}
	from := *slot.Name
	if target == ma.DefaultName {
		e.errorf("error: %q is not a named account", target)
		return 1
	}
	if target, err = e.account(target); err != nil {
		return e.fail(err)
	}
	// ~/.claude can lead to it through one of its names, which then cannot be changed
	if target == e.known(from) && e.slotIsDirect(target) {
		e.printf("%s is already active", target)
		return 0
	}
	if !e.mayUse(target, "Make it the active account anyway?") {
		return 1
	}
	procs, err := e.ScanClaude()
	if err != nil {
		return e.fail(fmt.Errorf("cannot scan processes: %w", err))
	}
	if err := e.checkAncestry(); err != nil {
		e.errorf("error: %v; refusing to switch because this command might run inside a Claude Code session", err)
		return 1
	}
	if anc := ancestorBlockers(procs); len(anc) > 0 {
		e.errorf("error: this command runs inside a Claude Code session that follows the slot:\n  %s", describe(anc))
		e.errorf("Switching would pull the rug from under it. Run `ccma use` from a plain terminal.")
		return 1
	}
	bl := blockers(procs)
	if len(bl) > 0 {
		doStop := p.Bools["stop"]
		if !doStop {
			e.errorf("%d Claude Code process(es) follow the slot:\n  %s", len(bl), describe(bl))
			if !e.confirm("Stop them with SIGTERM?", false) {
				e.errorf("refusing to switch; stop them yourself or pass --stop")
				return 1
			}
		}
		if code := e.stopAndReport(from, bl); code != 0 {
			return code
		}
		// a respawned blocker makes the switch unsafe
		procs, err = e.ScanClaude()
		if err != nil {
			return e.fail(err)
		}
		if bl := blockers(procs); len(bl) > 0 {
			e.errorf("error: blockers are still running or came back:\n  %s", describe(bl))
			return 1
		}
	}
	shims, err := e.verifiedSocketShims(from)
	if err != nil {
		return e.fail(err)
	}
	if len(shims) > 0 {
		e.printf("socket shims (do not block): %d (%s)", len(shims), pidList(shims))
	}
	res, err := ma.Activate(in, target, ma.SlotOptions{ExemptPids: append(pinnedPids(procs), shims...)})
	if err != nil {
		return e.fail(err)
	}
	e.printf("slot now points at %s (state %s)", target, res.State)
	return 0
}

// stopAndReport records the sessions of the blockers, sends SIGTERM, waits and reports. It
// returns non-zero if a blocker survives. It never sends SIGKILL.
func (e *Env) stopAndReport(account string, bl []CProc) int {
	in := e.Inputs()
	type rec struct {
		pid     int
		session string
		cwd     string
	}
	var recs []rec
	for _, b := range bl {
		r := rec{pid: b.PID}
		if s, err := ma.SessionOfPid(in, account, b.PID); err == nil && s.SessionID != nil {
			r.session = *s.SessionID
			if locs, err := ma.LocateSession(in, r.session); err == nil {
				for _, l := range locs {
					if l.Account == account && l.Cwd != nil {
						r.cwd = *l.Cwd
						break
					}
				}
			}
		}
		recs = append(recs, r)
	}
	for _, b := range bl {
		if err := e.Signal(b.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			e.errorf("error: cannot signal pid %d: %v", b.PID, err)
			return 1
		}
	}
	timeout, poll := e.StopTimeout, e.StopPoll
	if timeout == 0 {
		timeout = 30e9
	}
	if poll == 0 {
		poll = 500e6
	}
	deadline := e.Clock.Now().Add(timeout)
	for {
		procs, err := e.ScanClaude()
		if err != nil {
			return e.fail(err)
		}
		left := map[int]bool{}
		for _, p := range blockers(procs) {
			left[p.PID] = true
		}
		var alive []CProc
		for _, b := range bl {
			if left[b.PID] {
				alive = append(alive, b)
			}
		}
		if len(alive) == 0 {
			break
		}
		if !e.Clock.Now().Before(deadline) {
			e.errorf("error: still running after %s (no SIGKILL is ever sent):\n  %s", timeout, describe(alive))
			return 1
		}
		e.Sleep(poll)
	}
	for _, r := range recs {
		if r.session == "" {
			e.printf("stopped pid %d (no session recorded)", r.pid)
			continue
		}
		e.printf("stopped pid %d, session %s:%s", r.pid, account, r.session)
		if r.cwd != "" {
			e.printf("  resume: cd %s && claude --resume %s", shellQuote(r.cwd), r.session)
		} else {
			e.printf("  resume: claude --resume %s", r.session)
		}
		e.printf("  continue in another account: ccma move %s:%s <account>", account, r.session)
	}
	return 0
}

func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+=:,@") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
