package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// scanLimit is how much of a candidate file is read to recognise a wrapper.
const scanLimit = 64 << 10

var execInvocationRe = regexp.MustCompile(`ccma["']?\s+exec`)

// findClaude locates the real claude on PATH, skipping this binary, anything that resolves to it,
// anything named ccma and any ccma wrapper script. When CCMA_EXEC=1 is already set (this process
// was started by an earlier ccma exec) it is strict: only a real Claude Code binary qualifies, so
// a wrapper that this check cannot recognise cannot start a loop.
func (e *Env) findClaude() (string, error) {
	strict := e.Vars["CCMA_EXEC"] == "1"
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
		if filepath.Base(real) == "ccma" || e.isWrapper(cand, strict) {
			continue
		}
		return cand, nil
	}
	if strict {
		return "", errors.New("no real claude found on PATH (CCMA_EXEC=1: wrappers that call ccma are skipped)")
	}
	return "", errors.New("no claude found on PATH")
}

// isWrapper reports whether the file is a script that calls ccma. In strict mode it also rejects
// every text file that is not a node script, since only a real Claude Code binary may be run.
func (e *Env) isWrapper(path string, strict bool) bool {
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	buf := make([]byte, scanLimit)
	n, _ := io.ReadFull(f, buf)
	buf = buf[:n]
	if bytes.HasPrefix(buf, []byte("\x7fELF")) || bytes.IndexByte(buf, 0) >= 0 {
		return false // a binary
	}
	if bytes.Contains(buf, []byte("ccma")) && bytes.Contains(buf, []byte("exec")) && strict {
		return true
	}
	if execInvocationRe.Match(buf) {
		return true
	}
	for _, x := range []string{e.Executable, resolved(e.Executable)} {
		if x != "" && bytes.Contains(buf, []byte(x)) {
			return true
		}
	}
	if strict {
		// a text file passes only as a node script (the npm install of Claude Code)
		line, _, _ := bytes.Cut(buf, []byte("\n"))
		return !(bytes.HasPrefix(line, []byte("#!")) && bytes.Contains(line, []byte("node")))
	}
	return false
}

func resolved(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return ""
}

func (e *Env) execClaude(set map[string]string, unset []string, args []string) int {
	path, err := e.findClaude()
	if err != nil {
		e.errorf("error: %v", err)
		return 127
	}
	child := map[string]string{"CCMA_EXEC": "1"}
	for k, v := range set {
		child[k] = v
	}
	argv := append([]string{"claude"}, args...)
	err = e.Exec(path, argv, environ(e.Vars, child, unset))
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
