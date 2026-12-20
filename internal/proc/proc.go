// Package proc is the process table ccma uses to find Claude Code processes.
package proc

import (
	"path/filepath"
	"strconv"
	"strings"
)

// Proc is one process of the user.
type Proc struct {
	PID  int
	PPID int
	Argv []string
	// Exe is the target of /proc/<pid>/exe, empty when unreadable.
	Exe string
}

// Table is the process table seam. Tests use a fake; Linux reads /proc.
type Table interface {
	// List returns every process of the user.
	List() ([]Proc, error)
	// Environ returns the environment of a process. An error means it cannot be read.
	Environ(pid int) (map[string]string, error)
}

// IsClaude reports whether p is a Claude Code process: argv[0] has the base name claude, or the
// executable lies under a claude/versions/ directory, or the command line mentions
// @anthropic-ai/claude-code.
func IsClaude(p Proc) bool {
	if len(p.Argv) > 0 && filepath.Base(p.Argv[0]) == "claude" {
		return true
	}
	if strings.Contains(p.Exe, "/claude/versions/") {
		return true
	}
	return strings.Contains(strings.Join(p.Argv, " "), "@anthropic-ai/claude-code")
}

// ParseStatPPID returns the parent pid from the text of /proc/<pid>/stat. The command name is
// parenthesised and may contain spaces and parentheses, so fields count from after the last ")".
func ParseStatPPID(stat string) (int, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(stat[i+1:])
	if len(f) < 2 {
		return 0, false
	}
	n, err := strconv.Atoi(f[1])
	if err != nil {
		return 0, false
	}
	return n, true
}

// ParseCmdline splits the contents of /proc/<pid>/cmdline (NUL separated).
func ParseCmdline(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	s := strings.TrimSuffix(string(b), "\x00")
	return strings.Split(s, "\x00")
}

// ParseEnviron parses the contents of /proc/<pid>/environ (NUL separated KEY=VALUE entries).
func ParseEnviron(b []byte) map[string]string {
	out := map[string]string{}
	for _, kv := range strings.Split(string(b), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			out[k] = v
		}
	}
	return out
}
