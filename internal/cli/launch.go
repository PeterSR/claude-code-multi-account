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
// anything named ccma and any ccma wrapper script. When CLAUDE_CODE_MULTI_ACCOUNT_CLI_EXEC=1 is already set (this process
// was started by an earlier ccma exec) it is strict: only a real Claude Code binary qualifies, so
// a wrapper that this check cannot recognise cannot start a loop.
func (e *Env) findClaude() (string, error) {
	strict := e.Vars["CLAUDE_CODE_MULTI_ACCOUNT_CLI_EXEC"] == "1"
	self := e.Executable
	if r, err := filepath.EvalSymlinks(self); err == nil {
		self = r
	}
	for _, dir := range filepath.SplitList(e.Vars["PATH"]) {
		if dir == "" {
			continue
		}
		cand := e.claudeIn(dir)
		if cand == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(cand)
		if err != nil {
			continue
		}
		if self != "" && real == self {
			continue
		}
		if strings.TrimSuffix(filepath.Base(real), ".exe") == "ccma" || e.isWrapper(cand, strict) {
			continue
		}
		return cand, nil
	}
	if strict {
		return "", errors.New("no real claude found on PATH (CLAUDE_CODE_MULTI_ACCOUNT_CLI_EXEC=1: wrappers that call ccma are skipped)")
	}
	return "", errors.New("no claude found on PATH")
}

// claudeIn is the program that claude starts from a directory of PATH, empty when it has none.
func (e *Env) claudeIn(dir string) string {
	names := []string{"claude"}
	if e.Platform == ma.PlatformWin32 {
		names = []string{"claude.exe", "claude.cmd"} // no execute bits there, the extension says it
	}
	for _, n := range names {
		p := filepath.Join(dir, n)
		fi, err := os.Stat(p)
		if err == nil && fi.Mode().IsRegular() && (e.Platform == ma.PlatformWin32 || fi.Mode()&0o111 != 0) {
			return p
		}
	}
	return ""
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

// claudeCommand finds claude and builds its argv and environment.
func (e *Env) claudeCommand(change ma.EnvDelta, args []string) (path string, argv, env []string, err error) {
	path, err = e.findClaude()
	if err != nil {
		return "", nil, nil, err
	}
	env = ma.ApplyEnv(e.Platform, environ(e.Vars), change)
	env = ma.ApplyEnv(e.Platform, env, ma.EnvDelta{Set: map[string]string{"CLAUDE_CODE_MULTI_ACCOUNT_CLI_EXEC": "1"}})
	return path, append([]string{"claude"}, args...), env, nil
}

func (e *Env) execClaude(change ma.EnvDelta, args []string) int {
	path, argv, env, err := e.claudeCommand(change, args)
	if err != nil {
		e.errorf("error: %v", err)
		return 127
	}
	err = e.Exec(path, argv, env)
	e.errorf("error: exec %s: %v", path, err)
	return 127
}

// execHere runs claude where neither a binding nor a slot chose an account, so nearly as without this
// tool.
func (e *Env) execHere(args []string) int {
	l, err := ma.LaunchEnv(e.Inputs(), e.resolveOptions())
	if err != nil {
		return e.fail(err)
	}
	return e.execClaude(l.EnvDelta, args)
}

// cmdExec is what the shim calls. It replaces itself with claude, pinned to the directory's
// account, else to the active one.
func cmdExec(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 0 {
		e.errorf("usage: ccma exec [-- args]")
		return 2
	}
	if e.Vars["CLAUDE_CONFIG_DIR"] != "" {
		// it decides, but with the other variable every account would use one login
		return e.execClaude(ma.EnvDelta{Unset: []string{ma.EnvSecureStorageConfigDir}}, p.Rest)
	}
	c, err := e.chooseHere(p.Rest)
	if err != nil {
		return e.fail(err)
	}
	if c.name == "" || (!c.bound && c.name == ma.DefaultName) {
		return e.execHere(p.Rest)
	}
	a, err := e.find(c.name)
	if err != nil {
		return e.fail(err)
	}
	if !e.mayLaunch(c.name) {
		return 1
	}
	e.announce(c, a.OverriddenBy, c.bound)
	return e.execClaude(a.LaunchEnv, p.Rest)
}

// announce says which account runs and why.
func (e *Env) announce(c *choice, overridden []string, always bool) {
	if c.warning != "" {
		e.errorf("warning: %s", c.warning)
	}
	e.warnOverridden(overridden)
	if always {
		e.errorf("running claude as %s (%s)", c.name, c.why)
	}
}

func (e *Env) warnOverridden(by []string) {
	if len(by) > 0 {
		e.errorf("warning: these still override the login: %s", strings.Join(by, ", "))
	}
}

// cmdRun launches claude under an account: the one named, one of a pool, or the directory's. In a
// terminal it stays around to offer the next account when this one runs out.
func cmdRun(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) > 1 {
		e.errorf("usage: ccma run [account|@pool] [-- args]")
		return 2
	}
	var c *choice
	if len(p.Pos) == 0 {
		c, err = e.chooseHere(p.Rest)
	} else if pool, ok := strings.CutPrefix(p.Pos[0], "@"); ok {
		c, err = e.choosePool(&choice{pool: pool, bound: true, why: "pool " + pool}, p.Rest)
	} else {
		var name string
		if name, err = e.account(p.Pos[0]); err == nil {
			c = e.choiceFor(name)
		}
	}
	if err != nil {
		return e.fail(err)
	}
	if c.name == "" {
		return e.execHere(p.Rest)
	}
	a, err := e.find(c.name)
	if err != nil {
		return e.fail(err)
	}
	if !e.mayLaunch(c.name) {
		return 1
	}
	e.announce(c, a.OverriddenBy, true)
	if e.Terminal && !printMode(p.Rest) {
		return e.supervise(launch{account: c.name, args: p.Rest, from: c})
	}
	return e.execClaude(a.LaunchEnv, p.Rest)
}
