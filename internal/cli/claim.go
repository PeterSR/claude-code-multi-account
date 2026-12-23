package cli

import (
	"os"
	"path/filepath"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// cmdClaim ties a directory to an account, or releases it (spec A3).
func cmdClaim(e *Env, args []string, add bool) int {
	verb := map[bool]string{true: "claim", false: "unclaim"}[add]
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) < 1 || len(p.Pos) > 2 {
		e.errorf("usage: ccma %s <account> [DIR]", verb)
		return 2
	}
	name, dir := p.Pos[0], e.Cwd
	if len(p.Pos) == 2 {
		dir = p.Pos[1]
		if dir == "~" { // not every shell expands it
			dir = e.Home
		} else if rest, ok := strings.CutPrefix(dir, "~/"); ok {
			dir = filepath.Join(e.Home, rest)
		} else if !filepath.IsAbs(dir) {
			dir = filepath.Join(e.Cwd, dir)
		}
	}
	dir = filepath.Clean(dir)
	in := e.Inputs()
	if !add {
		if _, err := ma.Unclaim(in, name, dir); err != nil {
			return e.fail(err)
		}
		e.printf("%s does not claim %s", name, dir)
		return 0
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		e.errorf("error: %s is not a directory", dir)
		return 1
	}
	if _, err := ma.Claim(in, name, dir); err != nil {
		return e.fail(err)
	}
	e.printf("%s claims %s", name, dir)
	if list, err := ma.List(in); err == nil {
		for _, c := range list.Conflicts {
			e.errorf("warning: %s is claimed by %s; nothing starts there until one is released",
				c.Path, strings.Join(c.Accounts, " and "))
		}
	}
	return 0
}
