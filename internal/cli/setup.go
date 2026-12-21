package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// setupFiles are the JSON files setup backs up and rewrites, relative to the config dir, plus the
// global config. Paths are returned for a given base directory.
func setupFiles(configDir string) []string {
	var out []string
	if m, err := filepath.Glob(filepath.Join(configDir, "plugins", "*.json")); err == nil {
		out = append(out, m...)
	}
	out = append(out, filepath.Join(configDir, "settings.json"))
	return out
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(src); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.WriteFile(dst, data, mode)
}

type linkFix struct{ path, target, newTarget string }

// scanLinks finds symbolic links in dir (top level), dir/skills, dir/agents and dir/commands whose
// absolute target starts with <home>/.claude/.
func scanLinks(home, dir, newName string) []linkFix {
	old := filepath.Join(home, ".claude") + "/"
	var out []linkFix
	for _, d := range []string{dir, filepath.Join(dir, "skills"), filepath.Join(dir, "agents"), filepath.Join(dir, "commands")} {
		ents, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, en := range ents {
			p := filepath.Join(d, en.Name())
			fi, err := os.Lstat(p)
			if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
				continue
			}
			t, err := os.Readlink(p)
			if err != nil || !strings.HasPrefix(t, old) {
				continue
			}
			out = append(out, linkFix{p, t, filepath.Join(home, ".claude-"+newName) + "/" + strings.TrimPrefix(t, old)})
		}
	}
	return out
}

func repoint(l linkFix) error {
	tmp := l.path + ".claude-code-multi-account-tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(l.newTarget, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, l.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func cmdSetup(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"yes"}, nil)
	if err != nil || len(p.Pos) != 1 {
		e.errorf("usage: ccma setup <name> [--yes]")
		return 2
	}
	name := p.Pos[0]
	in := e.Inputs()
	// 1. refuse unless every precondition holds
	if e.Platform != ma.PlatformLinux {
		e.errorf("error: setup is Linux only for now (the login is not a file on %s)", e.Platform)
		return 1
	}
	if !ma.ValidName(name) || name == ma.DefaultName {
		e.errorf("error: %q is not a valid account name", name)
		return 1
	}
	for _, r := range ma.ReservedNames() {
		if r == name {
			e.errorf("error: %q is a reserved account name", name)
			return 1
		}
	}
	slot, err := ma.Slot(in)
	if err != nil {
		return e.fail(err)
	}
	if slot.State != ma.SlotUnmanaged {
		e.errorf("error: slot is %s, setup needs an unmanaged slot", slot.State)
		return 1
	}
	acct := filepath.Join(e.Home, ".claude-"+name)
	if _, err := os.Lstat(acct); err == nil {
		e.errorf("error: %s already exists", acct)
		return 1
	}
	procs, err := e.ScanClaude()
	if err != nil {
		return e.fail(err)
	}
	if err := e.checkAncestry(); err != nil {
		e.errorf("error: %v; refusing to set up because this command might run inside a Claude Code session", err)
		return 1
	}
	if len(procs) > 0 {
		e.errorf("error: Claude Code processes are running (pinned ones too, they write ~/.claude paths):\n  %s", describe(procs))
		e.errorf("Close every session, including the one running this command, then run setup from a plain terminal.")
		return 1
	}
	// 2. pre-0.3 leftovers
	e.reportLegacy()
	// 3. backup
	claudeDir := filepath.Join(e.Home, ".claude")
	stamp := e.Clock.Now().UTC().Format("20060102T150405Z")
	backupName := ".claude-code-multi-account-backup-" + stamp
	// a backup folder left by an earlier attempt that stopped before Adopt is reused
	if old, _ := filepath.Glob(filepath.Join(claudeDir, ".claude-code-multi-account-backup-*")); len(old) > 0 {
		sort.Strings(old)
		backupName = filepath.Base(old[len(old)-1])
	}
	backupDir := filepath.Join(claudeDir, backupName)
	type item struct{ src, rel string }
	var items []item
	for _, f := range setupFiles(claudeDir) {
		items = append(items, item{f, strings.TrimPrefix(f, claudeDir+"/")})
	}
	globalCfg := filepath.Join(e.Home, ".claude.json")
	if _, err := os.Lstat(globalCfg); err != nil {
		globalCfg = filepath.Join(claudeDir, ".claude.json")
	}
	items = append(items, item{globalCfg, ".claude.json"})
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return e.fail(err)
	}
	backed := 0
	for _, it := range items {
		if fi, err := os.Stat(it.src); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if err := copyFile(it.src, filepath.Join(backupDir, it.rel)); err != nil {
			e.errorf("error: backup of %s failed: %v", it.src, err)
			return 1
		}
		backed++
	}
	e.printf("backed up %d file(s) to %s (it moves with the account)", backed, filepath.Join(acct, backupName))
	// 6. adopt (before the rewrites, so a refusal leaves everything but the backup untouched)
	if _, err := ma.Adopt(in, name, ma.SlotOptions{}); err != nil {
		e.errorf("Nothing was changed apart from the backup folder %s.", backupDir)
		return e.fail(err)
	}
	e.printf("adopted ~/.claude as %s; ~/.claude and ~/.claude.json are now links", acct)
	// 4. rewrite absolute paths in the account's JSON files
	from := filepath.Join(e.Home, ".claude") + "/"
	to := acct + "/"
	total := 0
	var manual, symlinks []string
	for _, f := range append(setupFiles(acct), filepath.Join(acct, ".claude.json")) {
		res, err := rewriteFile(f, from, to)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				e.errorf("warning: could not rewrite %s: %v (the backup is in %s)", f, err, filepath.Join(acct, backupName))
			}
			continue
		}
		for _, m := range res.Manual {
			manual = append(manual, f+": "+m)
		}
		if res.Symlink {
			symlinks = append(symlinks, f)
			if res.N > 0 {
				e.errorf("warning: %s is a symbolic link, not rewritten; it holds %d path(s) into ~/.claude/ to edit by hand", f, res.N)
			} else {
				e.errorf("warning: %s is a symbolic link, not rewritten (it holds no path into ~/.claude/)", f)
			}
			continue
		}
		if res.N > 0 {
			e.printf("rewrote %d path(s) in %s", res.N, f)
			total += res.N
		}
	}
	e.printf("rewrote %d path(s) in total", total)
	if len(manual) > 0 {
		e.printf("these values use ~ or $HOME and need a manual edit (they follow the slot, not this account):")
		for _, m := range manual {
			e.printf("  %s", m)
		}
	}
	// 5. links in accounts that point at ~/.claude/
	e.fixLinks(name, acct, p.Bools["yes"])
	// 7. what next
	e.printf("")
	e.printf("next: run `ccma shim` to see how to make plain `claude` pin itself to the active account.")
	e.printf("to undo (with no Claude Code process running): remove the links ~/.claude and ~/.claude.json,")
	e.printf("then `mv %s ~/.claude` and `mv ~/.claude/.claude.json ~/.claude.json`.", acct)
	e.printf("the original files are in %s (inside the adopted account, so after the move", filepath.Join(acct, backupName))
	e.printf("they are in ~/.claude/%s): copy them back over the rewritten ones.", backupName)
	e.printf("undo also needs: paths rewritten to %s/ in settings.json, plugins/*.json and .claude.json", acct)
	e.printf("(restore those files from the backup) and any repointed links in other accounts (point")
	e.printf("them back at ~/.claude/...). The backup folder can be deleted once you are sure.")
	return 0
}

func (e *Env) fixLinks(newName, newDir string, yes bool) {
	dirs := []string{newDir}
	if list, err := ma.List(e.Inputs()); err == nil {
		for _, a := range list.Accounts {
			if a.Name != ma.DefaultName && a.State == ma.StateOK && a.ConfigDir != newDir {
				dirs = append(dirs, a.ConfigDir)
			}
		}
	}
	var fixes []linkFix
	for _, d := range dirs {
		fixes = append(fixes, scanLinks(e.Home, d, newName)...)
	}
	sort.Slice(fixes, func(i, j int) bool { return fixes[i].path < fixes[j].path })
	if len(fixes) == 0 {
		e.printf("no links point into ~/.claude/")
		return
	}
	e.printf("links that point into ~/.claude/ (which is now whichever account is active):")
	for _, f := range fixes {
		e.printf("  %s -> %s  (would become %s)", f.path, f.target, f.newTarget)
	}
	if !e.confirm("Repoint these links?", yes) {
		e.printf("left as they are")
		return
	}
	for _, f := range fixes {
		if err := repoint(f); err != nil {
			e.errorf("warning: could not repoint %s: %v", f.path, err)
		}
	}
	e.printf("repointed %d link(s)", len(fixes))
}

// reportLegacy names pre-0.3 spec leftovers, which the libraries ignore now.
func (e *Env) reportLegacy() {
	var found []string
	if _, err := os.Lstat(filepath.Join(e.Home, ".claude-account")); err == nil {
		found = append(found, "~/.claude-account (the old account file)")
	}
	dirs, _ := filepath.Glob(filepath.Join(e.Home, ".claude-*"))
	dirs = append(dirs, filepath.Join(e.Home, ".claude"))
	for _, d := range dirs {
		if _, err := os.Lstat(filepath.Join(d, ".multi-account.json")); err == nil {
			found = append(found, strings.Replace(d, e.Home, "~", 1)+"/.multi-account.json")
		}
	}
	if _, ok := e.Vars["CLAUDE_MULTI_ACCOUNT"]; ok {
		found = append(found, "CLAUDE_MULTI_ACCOUNT in the environment")
	}
	if len(found) == 0 {
		return
	}
	e.printf("pre-0.3 spec names found (the libraries ignore them now, rename or remove them):")
	for _, f := range found {
		e.printf("  %s", f)
	}
}
