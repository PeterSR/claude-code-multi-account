package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

const aliasUsage = `usage: ccma alias add <account> <new name> [--link]
       ccma alias rename <name> <new name> [--yes]
       ccma alias remove <name> [--link] [--yes]`

// cmdAlias changes the names of an account. Its directory stays where it is.
func cmdAlias(e *Env, args []string) int {
	usage := func() int { e.errorf("%s", aliasUsage); return 2 }
	if len(args) == 0 {
		return usage()
	}
	p, err := parseArgs(args[1:], []string{"link", "yes"}, nil)
	if err != nil {
		return usage()
	}
	opts := ma.AliasOptions{Link: p.Bools["link"]}
	if opts.Link && e.Platform != ma.PlatformDarwin {
		e.errorf("--link is for macOS; here a name always is a link in the home directory")
		return 2
	}
	in := e.Inputs()
	var r *ma.AliasResult
	switch {
	case args[0] == "add" && len(p.Pos) == 2:
		if opts.Link && !e.confirm("~/.claude-"+p.Pos[1]+" will need its own sign-in, with the same account. Make the link?", p.Bools["yes"]) {
			e.errorf("nothing was changed; pass --yes to make it without asking")
			return 1
		}
		r, err = ma.AddAlias(in, p.Pos[0], p.Pos[1], opts)
	case args[0] == "rename" && len(p.Pos) == 2 && !opts.Link:
		if !e.releaseName(p.Pos[0], "Rename it", p.Bools["yes"]) {
			return 1
		}
		r, err = ma.RenameAlias(in, p.Pos[0], p.Pos[1])
	case args[0] == "remove" && len(p.Pos) == 1:
		if !e.releaseName(p.Pos[0], "Remove it", p.Bools["yes"]) {
			return 1
		}
		r, err = ma.RemoveAlias(in, p.Pos[0], opts)
	default:
		return usage()
	}
	if err != nil {
		return e.fail(err)
	}
	e.printf("%s is called %s", r.Home, strings.Join(r.Aliases, ", "))
	return 0
}

// releaseName checks that nothing depends on the link ~/.claude-<name>, and says so when it does. A
// claude that runs with it would make a new directory there when it next writes a file.
func (e *Env) releaseName(name, question string, yes bool) bool {
	link := filepath.Join(e.Home, ".claude-"+name)
	h, err := e.home(name)
	if err != nil {
		e.fail(err)
		return false
	}
	if _, err := os.Lstat(link); err != nil || h == nil || h.ID == nil {
		return true // nobody can use it, or the library refuses anyway and says why
	}
	procs, err := e.ScanClaude()
	if err != nil {
		e.fail(err)
		return false
	}
	var using []CProc
	for _, p := range procs {
		relative := p.ConfigDir != "" && !filepath.IsAbs(p.ConfigDir)
		if p.Unreadable || relative || sameEntry(p.ConfigDir, link) {
			p.Why = "runs with CLAUDE_CONFIG_DIR=" + p.ConfigDir
			if p.Unreadable {
				p.Why = "may use " + link + " (its environment cannot be read)"
			}
			using = append(using, p)
		}
	}
	if len(using) > 0 {
		e.errorf("error: %s is in use; stop these first:\n  %s", link, describe(using))
		return false
	}
	files := e.mentions(name)
	if len(files) == 0 {
		return true
	}
	e.printf("these files name %s and would have to be edited:", link)
	for _, f := range files {
		e.printf("  %s", f)
	}
	if e.confirm(question+" anyway?", yes) {
		return true
	}
	e.errorf("nothing was changed; pass --yes to go on without asking")
	return false
}

// mentions lists the settings and plugin files, of every account, that hold the path of a name.
func (e *Env) mentions(name string) []string {
	homes, err := ma.Homes(e.Inputs())
	if err != nil {
		return nil
	}
	re := regexp.MustCompile(`\.claude-` + regexp.QuoteMeta(name) + `([^A-Za-z0-9_-]|$)`)
	var out []string
	for _, h := range homes {
		for _, f := range setupFiles(h.ConfigDir) {
			if b, err := os.ReadFile(f); err == nil && re.Match(b) && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out
}
