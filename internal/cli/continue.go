package cli

import (
	"strings"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// maxHops bounds how often one `ccma run` carries on to another account.
const maxHops = 10

// SpawnSpec describes a claude that ccma waits for.
type SpawnSpec struct {
	Path string
	Argv []string
	Env  []string
	Dir  string
}

// launch is one supervised claude.
type launch struct {
	account string
	args    []string
	dir     string // empty: the current directory
	from    *choice
}

// supervise runs claude as a child and waits. When the account ran out during the run it offers to
// continue the session on the next account, and so on. The exit code is that of the last claude.
func (e *Env) supervise(l launch) int {
	for hop := 0; ; hop++ {
		env, err := ma.Env(e.Inputs(), l.account, ma.EnvOptions{})
		if err != nil {
			return e.fail(err)
		}
		path, argv, environ, err := e.claudeCommand(env.Set, env.Unset, l.args)
		if err != nil {
			e.errorf("error: %v", err)
			return 127
		}
		wasLimited := !e.limitedUntil(l.account).IsZero()
		start := e.Clock.Now()
		watch := e.watchSession(l.account)
		code, signaled, err := e.Spawn(SpawnSpec{Path: path, Argv: argv, Env: environ, Dir: l.dir}, watch.start)
		id := watch.stop()
		if err != nil {
			e.errorf("error: %v", err)
			return 127
		}
		if signaled || hop >= maxHops {
			return code // stopped from outside: never start another one
		}
		e.recordFor(l.account, e.usageLimits(l.account))
		until := e.limitedUntil(l.account)
		if until.IsZero() || wasLimited {
			return code // not limited, or the user already chose to run it while limited
		}
		if id == "" {
			id = e.sessionSince(l.account, start)
		}
		if id == "" {
			return code
		}
		next, ok := e.offer(l, id, until)
		if !ok {
			return code
		}
		l = *next
	}
}

// offer asks whether to continue the session on the next account and moves it there.
func (e *Env) offer(l launch, id string, until time.Time) (*launch, bool) {
	e.errorf("%s is limited until %s.", l.account, e.when(until))
	next, err := e.next(l.from, l.account)
	if err != nil {
		e.fail(err)
		return nil, false
	}
	if next == "" {
		e.errorf("no other account is available")
		return nil, false
	}
	res, code := e.moveSession(l.account+":"+id, next, "Continue this session as "+next+"?", false, false)
	if code != 0 {
		return nil, false
	}
	return resumed(res, next, nil, l.from), true
}

func resumed(res *ma.MoveResult, account string, extra []string, from *choice) *launch {
	l := &launch{account: account, args: append(append([]string{}, res.Resume.Args...), extra...), from: from}
	if res.Resume.Cwd != nil {
		l.dir = *res.Resume.Cwd
	}
	return l
}

// cmdContinue moves the newest session of this directory to another account and resumes it there.
func cmdContinue(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"yes", "allow-org-change"}, []string{"from"})
	if err != nil || len(p.Pos) > 1 {
		e.errorf("usage: ccma continue [account] [--from account] [--yes] [--allow-org-change] [-- args]")
		return 2
	}
	if !e.Terminal {
		e.errorf("continue starts claude and needs a terminal; use ccma move instead")
		return 1
	}
	in := e.Inputs()
	rows, err := ma.SessionsForAll(in, e.Cwd)
	if err != nil {
		return e.fail(err)
	}
	from, id := p.Strs["from"], ""
	for _, r := range rows {
		if strings.HasPrefix(r.ID, "agent-") || (from != "" && r.Account != from) {
			continue // agent-: subagent transcripts of older versions
		}
		from, id = r.Account, r.ID
		break
	}
	if id == "" {
		e.errorf("no session to continue in %s", e.Cwd)
		return 1
	}
	c := e.choiceFor(from)
	var target string
	if len(p.Pos) == 1 {
		target = p.Pos[0]
	} else if target, err = e.next(c, from); err != nil {
		return e.fail(err)
	}
	if target == "" {
		e.errorf("no other account is available")
		return 1
	}
	res, code := e.moveSession(from+":"+id, target, "Continue the newest session here ("+from+":"+id+") as "+target+"?",
		p.Bools["yes"], p.Bools["allow-org-change"])
	if code != 0 {
		return code
	}
	return e.supervise(*resumed(res, target, p.Rest, c))
}

// sessionSince is the newest session of this directory written since start, for when claude did
// not record its session id.
func (e *Env) sessionSince(account string, start time.Time) string {
	r, err := ma.SessionsFor(e.Inputs(), account, e.Cwd)
	if err != nil {
		return ""
	}
	for _, s := range r.Sessions { // newest first
		t, err := time.Parse(time.RFC3339Nano, s.Mtime)
		if err != nil || t.Before(start.Add(-2*time.Second)) {
			return ""
		}
		if !strings.HasPrefix(s.ID, "agent-") {
			return s.ID
		}
	}
	return ""
}

// sessionWatch follows the session id claude records for its pid; it changes on /clear and /resume.
type sessionWatch struct {
	e       *Env
	account string
	id      string
	quit    chan struct{}
	done    chan struct{}
}

func (e *Env) watchSession(account string) *sessionWatch {
	return &sessionWatch{e: e, account: account}
}

func (w *sessionWatch) read(pid int) {
	if r, err := ma.SessionOfPid(w.e.Inputs(), w.account, pid); err == nil && r.SessionID != nil && sessionIDRe.MatchString(*r.SessionID) {
		w.id = *r.SessionID
	}
}

func (w *sessionWatch) start(pid int) {
	w.quit, w.done = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(w.done)
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			w.read(pid)
			select {
			case <-t.C:
			case <-w.quit:
				w.read(pid)
				return
			}
		}
	}()
}

func (w *sessionWatch) stop() string {
	if w.quit != nil {
		close(w.quit)
		<-w.done
	}
	return w.id
}

// usageLimits turns the usage Claude Code cached for the account into limit entries. A stale cache
// or a window without a coming reset gives nothing.
func (e *Env) usageLimits(account string) []ma.LimitEntry {
	u, err := ma.Usage(e.Inputs(), account)
	if err != nil || u == nil || u.Stale {
		return nil
	}
	var out []ma.LimitEntry
	for key, w := range u.Windows {
		if w.Utilization == nil || *w.Utilization < 100 || w.ResetsAt == nil {
			continue
		}
		until, err := time.Parse(time.RFC3339Nano, *w.ResetsAt)
		if err != nil || !until.After(e.Clock.Now()) {
			continue
		}
		en := ma.LimitEntry{Window: key, Until: until.UTC().Truncate(time.Second), Reason: "rate_limit"}
		if model, ok := strings.CutPrefix(key, "seven_day_"); ok && (model == "opus" || model == "sonnet") {
			en.Window, en.Model = "seven_day", &model
		} else if key != "five_hour" && key != "seven_day" {
			continue // not a limit on Claude Code itself
		}
		out = append(out, en)
	}
	return out
}

// printMode reports a run that has no conversation to carry on.
func printMode(args []string) bool {
	for _, a := range args {
		if a == "-p" || a == "--print" || strings.HasPrefix(a, "--print=") {
			return true
		}
	}
	return false
}
