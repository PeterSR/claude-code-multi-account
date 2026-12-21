package cli

import (
	"errors"
	"fmt"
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

// backup copies the files of a directory that rewriteHome changes to a folder inside it, which moves
// along with the directory. It returns the name of that folder.
func (e *Env) backup(dir, globalCfg string) (string, error) {
	name := ".claude-code-multi-account-backup-" + e.Clock.Now().UTC().Format("20060102T150405Z")
	// a backup folder left by an earlier attempt that stopped before the move is reused
	if old, _ := filepath.Glob(filepath.Join(dir, ".claude-code-multi-account-backup-*")); len(old) > 0 {
		sort.Strings(old)
		name = filepath.Base(old[len(old)-1])
	}
	to := filepath.Join(dir, name)
	if err := os.MkdirAll(to, 0o700); err != nil {
		return "", err
	}
	copies := map[string]string{globalCfg: ".claude.json"}
	for _, f := range setupFiles(dir) {
		rel, err := filepath.Rel(dir, f)
		if err != nil {
			return "", err
		}
		copies[f] = rel
	}
	n := 0
	for src, rel := range copies {
		if fi, err := os.Stat(src); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if err := copyFile(src, filepath.Join(to, rel)); err != nil {
			return "", fmt.Errorf("backup of %s failed: %w", src, err)
		}
		n++
	}
	e.printf("backed up %d file(s) to %s, which moves with the account", n, to)
	return name, nil
}

// rewriteHome changes absolute paths below oldDir to newDir in the JSON files of the account that is
// now in newDir.
func (e *Env) rewriteHome(newDir, oldDir, backupDir string) {
	total := 0
	var manual []string
	for _, f := range append(setupFiles(newDir), filepath.Join(newDir, ".claude.json")) {
		res, err := rewriteFile(f, oldDir, newDir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				e.errorf("warning: could not rewrite %s: %v (the backup is in %s)", f, err, backupDir)
			}
			continue
		}
		for _, m := range res.Manual {
			manual = append(manual, f+": "+m)
		}
		if res.Symlink {
			if res.N > 0 {
				e.errorf("warning: %s is a symbolic link, not rewritten; it holds %d path(s) into %s to edit by hand", f, res.N, e.tilde(oldDir))
			} else {
				e.errorf("warning: %s is a symbolic link, not rewritten (it holds no path into %s)", f, e.tilde(oldDir))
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
		e.printf("these values name %s with ~ or $HOME and need a manual edit:", e.tilde(oldDir))
		for _, m := range manual {
			e.printf("  %s", m)
		}
	}
}

type linkFix struct{ path, target, newTarget string }

// scanLinks finds symbolic links in dir (top level), dir/skills, dir/agents and dir/commands whose
// absolute target is below oldDir.
func scanLinks(dir, oldDir, newDir string) []linkFix {
	old := oldDir + string(filepath.Separator)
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
			out = append(out, linkFix{p, t, filepath.Join(newDir, strings.TrimPrefix(t, old))})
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
	if e.Platform == ma.PlatformDarwin {
		e.errorf("error: there is no active account to switch on macOS, since the login of ~/.claude is not a file.")
		e.errorf("Use accounts side by side instead: `ccma create <name>`, `ccma run <name>` and `ccma claim`.")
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
	// 3. backup, inside the directory so it moves along
	claudeDir := filepath.Join(e.Home, ".claude")
	globalCfg := filepath.Join(e.Home, ".claude.json")
	if _, err := os.Lstat(globalCfg); err != nil {
		globalCfg = filepath.Join(claudeDir, ".claude.json")
	}
	backupName, err := e.backup(claudeDir, globalCfg)
	if err != nil {
		return e.fail(err)
	}
	// 4. adopt (before the rewrites, so a refusal leaves everything but the backup untouched)
	if _, err := ma.Adopt(in, name, ma.SlotOptions{}); err != nil {
		e.errorf("Nothing was changed apart from the backup folder %s.", filepath.Join(claudeDir, backupName))
		return e.fail(err)
	}
	h, err := e.home(name)
	if err != nil {
		return e.fail(err)
	}
	if h == nil {
		e.errorf("error: %s was adopted but cannot be found", name)
		return 1
	}
	dir := h.ConfigDir
	backupDir := filepath.Join(dir, backupName)
	e.printf("adopted ~/.claude as %s, in %s; ~/.claude and ~/.claude.json are now links", name, dir)
	// 5. absolute paths in the account's JSON files, and links in accounts that point at ~/.claude
	e.rewriteHome(dir, claudeDir, backupDir)
	e.fixLinks(claudeDir, dir, p.Bools["yes"])
	// 6. what next
	e.printf("")
	e.printf("next: run `ccma shim` to see how to make plain `claude` pin itself to the active account.")
	e.printf("to undo (with no Claude Code process running): remove the links ~/.claude, ~/.claude.json and")
	e.printf("%s, then `mv %s ~/.claude` and `mv ~/.claude/.claude.json ~/.claude.json`.", e.tilde(acct), dir)
	e.printf("the original files are in %s (inside the adopted account, so after the move", backupDir)
	e.printf("they are in ~/.claude/%s): copy them back over the rewritten ones.", backupName)
	e.printf("undo also needs: any repointed links in other accounts pointed back at ~/.claude/... The backup")
	e.printf("folder can be deleted once you are sure.")
	return 0
}

// fixLinks offers to repoint the links in any account that lead below oldDir, which moved to newDir.
func (e *Env) fixLinks(oldDir, newDir string, yes bool) {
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
		fixes = append(fixes, scanLinks(d, oldDir, newDir)...)
	}
	sort.Slice(fixes, func(i, j int) bool { return fixes[i].path < fixes[j].path })
	if len(fixes) == 0 {
		e.printf("no links point into %s", e.tilde(oldDir))
		return
	}
	e.printf("links that point into %s:", e.tilde(oldDir))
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
