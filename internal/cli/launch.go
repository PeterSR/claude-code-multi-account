package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// findClaude locates the real claude on PATH, skipping this binary, anything that resolves to it,
// anything named ccma and any ccma shim script.
func (e *Env) findClaude() (string, error) {
	self := e.Executable
	if r, err := filepath.EvalSymlinks(self); err == nil {
		self = r
	}
	for _, dir := range filepath.SplitList(e.Vars["PATH"]) {
		if dir == "" {
			continue
		}
		cand := filepath.Join(dir, "claude")
		fi, err := os.Stat(cand)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0 {
			continue
		}
		real, err := filepath.EvalSymlinks(cand)
		if err != nil {
			continue
		}
		if self != "" && real == self {
			continue
		}
		if filepath.Base(real) == "ccma" || isShim(cand) {
			continue
		}
		return cand, nil
	}
	return "", errors.New("no claude found on PATH")
}

// isShim reports whether the file is a small text script calling `ccma exec`.
func isShim(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 1024)
	n, _ := f.Read(buf)
	buf = buf[:n]
	if bytes.HasPrefix(buf, []byte("\x7fELF")) || bytes.IndexByte(buf, 0) >= 0 {
		return false
	}
	return bytes.Contains(buf, []byte("ccma exec"))
}

func (e *Env) execClaude(set map[string]string, unset []string, args []string) int {
	path, err := e.findClaude()
	if err != nil {
		e.errorf("error: %v", err)
		return 127
	}
	argv := append([]string{"claude"}, args...)
	err = e.Exec(path, argv, environ(e.Vars, set, unset))
	e.errorf("error: exec %s: %v", path, err)
	return 127
}

func cmdExec(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 0 {
		e.errorf("usage: ccma exec [-- args]")
		return 2
	}
	if e.Vars["CLAUDE_CONFIG_DIR"] != "" {
		return e.execClaude(nil, nil, p.Rest)
	}
	slot, err := ma.Slot(e.Inputs())
	if err != nil || slot.State != ma.SlotManaged || slot.Name == nil {
		return e.execClaude(nil, nil, p.Rest)
	}
	env, err := ma.Env(e.Inputs(), *slot.Name, ma.EnvOptions{})
	if err != nil {
		return e.fail(err)
	}
	return e.execClaude(env.Set, env.Unset, p.Rest)
}

func cmdRun(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 1 {
		e.errorf("usage: ccma run <account|@pool> [-- args]")
		return 2
	}
	in := e.Inputs()
	target := p.Pos[0]
	name := target
	if pool, ok := strings.CutPrefix(target, "@"); ok {
		pick, err := ma.Pick(in, pool, e.Clock.Now(), "")
		if err != nil {
			return e.fail(err)
		}
		if pick.Account == nil {
			e.errorf("error: no available account in pool %q", pool)
			return 1
		}
		name = *pick.Account
	}
	if _, err := ma.Identity(in, name); err != nil { // gates: the account must exist and be ok
		return e.fail(err)
	}
	env, err := ma.Env(in, name, ma.EnvOptions{})
	if err != nil {
		return e.fail(err)
	}
	if len(env.OverriddenBy) > 0 {
		e.errorf("warning: these still override the login: %s", strings.Join(env.OverriddenBy, ", "))
	}
	e.errorf("running claude as %s", name)
	return e.execClaude(env.Set, env.Unset, p.Rest)
}
