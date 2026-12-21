package cli

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// cmdMoveHome moves the directory of an account to its fixed place, once, so that it can be renamed
// and have several names from then on.
func cmdMoveHome(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"yes"}, nil)
	if err != nil || len(p.Pos) != 1 {
		e.errorf("usage: ccma move-home <account> [--yes]")
		return 2
	}
	in := e.Inputs()
	name, err := e.account(p.Pos[0])
	if err != nil {
		return e.fail(err)
	}
	h, err := e.home(name)
	if err != nil {
		return e.fail(err)
	}
	switch {
	case h == nil:
		e.errorf("error: %s has no directory", name)
		return 1
	case h.ID != nil:
		e.printf("%s already has a fixed place: %s", name, h.ConfigDir)
		return 0
	case h.Kind == ma.DefaultName && e.Platform == ma.PlatformDarwin:
		e.errorf("error: ~/.claude cannot move on macOS: its login is stored without a path")
		return 1
	case h.Kind == ma.DefaultName:
		e.errorf("error: this is ~/.claude itself; `ccma setup <name>` moves it and gives it a name")
		return 1
	}
	// several names mean links to one directory, and only the directory can move
	src := ""
	for _, a := range h.Aliases {
		d := filepath.Join(e.Home, ".claude-"+a)
		if fi, err := os.Lstat(d); a != ma.DefaultName && err == nil && fi.IsDir() {
			name, src = a, d
		}
	}
	if src == "" {
		e.errorf("error: %s is a link to a directory outside this tool; it is not moved", h.ConfigDir)
		return 1
	}
	if e.Platform == ma.PlatformDarwin && len(h.Aliases) > 1 {
		e.errorf("error: other links lead to %s and would break; remove them first", src)
		return 1
	}
	procs, err := e.ScanClaude()
	if err != nil {
		return e.fail(fmt.Errorf("cannot scan processes: %w", err))
	}
	if err := e.checkAncestry(); err != nil {
		e.errorf("error: %v; refusing to move because this command might run inside a Claude Code session", err)
		return 1
	}
	if len(procs) > 0 {
		e.errorf("error: Claude Code is running, and may write to %s while it moves:\n  %s", src, describe(procs))
		e.errorf("Close every session, then run this from a plain terminal.")
		return 1
	}
	// they are not Claude Code processes, so the scan does not see them
	shims, err := e.runningSocketShims(name)
	if err != nil {
		return e.fail(err)
	}
	if len(shims) > 0 {
		e.errorf("error: socket shims are running, and hold paths into %s: pid %s", src, pidList(shims))
		e.errorf("Stop them, then run this again.")
		return 1
	}
	id := make([]byte, 6)
	if _, err := rand.Read(id); err != nil {
		return e.fail(err)
	}
	dst := filepath.Join(ma.OSDirs(in).Data, "homes", "h."+hex.EncodeToString(id))
	e.printf("%s moves to %s", src, dst)
	if e.Platform == ma.PlatformDarwin {
		e.printf("You will have to sign in to %s again. Start it with `ccma run %s` from then on: a script that sets", name, name)
		e.printf("CLAUDE_CONFIG_DIR to %s would make a new, empty directory there.", src)
	} else {
		e.printf("%s becomes a link to it, so everything that uses that path still works.", src)
	}
	if !e.confirm("Move it?", p.Bools["yes"]) {
		e.errorf("nothing was changed; pass --yes to move without asking")
		return 1
	}
	backup, err := e.backup(src, filepath.Join(src, ".claude.json"))
	if err != nil {
		return e.fail(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return e.fail(err)
	}
	if err := e.relocate(src, dst, name); err != nil {
		e.errorf("Nothing was moved. The backup folder %s can be deleted.", filepath.Join(src, backup))
		return e.fail(err)
	}
	e.printf("moved")
	if slices.Contains(h.Aliases, ma.DefaultName) {
		if _, err := ma.Activate(in, name, ma.SlotOptions{}); err != nil {
			e.errorf("warning: ~/.claude still goes through %s; run `ccma use %s`: %v", src, name, err)
		}
	}
	// names that were links to the old path keep working, but would break when this name is changed
	for _, a := range h.Aliases {
		if a == name || a == ma.DefaultName {
			continue
		}
		_, err := ma.RemoveAlias(in, a, ma.AliasOptions{})
		if err == nil {
			_, err = ma.AddAlias(in, name, a, ma.AliasOptions{})
		}
		if err != nil {
			e.errorf("warning: could not link the name %s straight to the account: %v", a, err)
		}
	}
	e.rewriteHome(dst, src, filepath.Join(dst, backup))
	e.fixLinks(src, dst, p.Bools["yes"])
	return 0
}
