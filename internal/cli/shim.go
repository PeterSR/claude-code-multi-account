package cli

import (
	"path/filepath"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// shimDir is the directory holding the PATH wrapper: $XDG_DATA_HOME/claude-code-multi-account/bin, else
// ~/.local/share/claude-code-multi-account/bin.
func (e *Env) shimDir() string {
	base := e.Vars["XDG_DATA_HOME"]
	if base == "" || !filepath.IsAbs(base) {
		base = filepath.Join(e.Home, ".local", "share")
	}
	return filepath.Join(base, "claude-code-multi-account", "bin")
}

func cmdShim(e *Env, args []string) int {
	if len(args) != 0 {
		e.errorf("usage: ccma shim")
		return 2
	}
	if e.Platform == ma.PlatformWin32 {
		e.printf("# PowerShell: add to the file that $PROFILE names")
		e.printf("function claude { ccma exec -- @args }")
		return 0
	}
	dir := e.shimDir()
	e.printf("# bash or zsh: add to ~/.bashrc or ~/.zshrc")
	e.printf("claude() { command ccma exec -- \"$@\"; }")
	e.printf("")
	e.printf("# fish: save as ~/.config/fish/functions/claude.fish")
	e.printf("function claude")
	e.printf("    command ccma exec -- $argv")
	e.printf("end")
	e.printf("")
	e.printf("# Tools that do not read shell functions (IDEs, the desktop app) need a wrapper")
	e.printf("# directory early in PATH. Create %s/claude with this content:", dir)
	e.printf("#!/bin/sh")
	e.printf("exec ccma exec -- \"$@\"")
	e.printf("")
	e.printf("# then:  chmod +x %s/claude  and put %s before the real claude in PATH.", dir, dir)
	if real, err := e.findClaude(); err == nil {
		e.printf("# The real claude on this machine is %s", real)
	} else {
		e.printf("# No real claude was found on PATH.")
	}
	e.printf("")
	e.printf("# WARNING: never overwrite the real claude binary with the wrapper. Keep the wrapper")
	e.printf("# in its own directory (%s), not next to the real binary.", strings.TrimSuffix(dir, "/"))
	return 0
}
