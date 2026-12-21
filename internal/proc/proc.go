// Package proc is the process table ccma uses to find Claude Code processes.
package proc

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Proc is one process of the user.
type Proc struct {
	PID  int
	PPID int
	Argv []string
	// Exe is the path of the program, empty when unreadable.
	Exe string
}

// Table is the process table seam. Tests use a fake.
type Table interface {
	// List returns every process of the user.
	List() ([]Proc, error)
	// Environ returns the environment of a process. An error means it cannot be read.
	Environ(pid int) (map[string]string, error)
}

// Parenter is implemented by tables that can read the parent of any process, not only those of
// the user (an ancestor owned by another user must still be seen). Walking the chain through it
// does not depend on List.
type Parenter interface {
	Parent(pid int) (int, error)
}

// IsClaude reports whether p is a Claude Code process: argv[0] has the base name claude, or the
// executable lies under a claude/versions/ directory, or it is a node process running a cli.js or
// cli.mjs of the @anthropic-ai/claude-code package.
func IsClaude(p Proc) bool {
	if len(p.Argv) > 0 && program(p.Argv[0]) == "claude" || p.Exe != "" && program(p.Exe) == "claude" {
		return true
	}
	if strings.Contains(filepath.ToSlash(p.Exe), "/claude/versions/") {
		return true
	}
	return isNodeCLI(p.Argv)
}

// program is the name of the program in argv[0], without the .exe of Windows.
func program(arg0 string) string {
	base := filepath.Base(arg0)
	if len(base) > 4 && strings.EqualFold(base[len(base)-4:], ".exe") {
		return strings.ToLower(base[:len(base)-4])
	}
	if runtime.GOOS == "windows" {
		return strings.ToLower(base) // names there have no case
	}
	return base
}

func isNodeCLI(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	rest, ok := strings.CutPrefix(program(argv[0]), "node")
	if rest == "js" || program(argv[0]) == "bun" {
		rest, ok = "", true
	}
	if !ok {
		return false
	}
	for _, c := range rest {
		if c < '0' || c > '9' {
			return false
		}
	}
	for _, a := range argv[1:] {
		if (strings.HasSuffix(a, "cli.js") || strings.HasSuffix(a, "cli.mjs")) && sdkOrCLI(filepath.ToSlash(a)) {
			return true
		}
	}
	return false
}

// sdkOrCLI says whether a script is Claude Code from its own package or from that of the Agent SDK.
func sdkOrCLI(path string) bool {
	return strings.Contains(path, "@anthropic-ai/claude-code/") || strings.Contains(path, "@anthropic-ai/claude-agent-sdk/")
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

// ParseProcargs reads what macOS returns for kern.procargs2: the number of arguments, the path of the
// program, padding, the arguments and the environment, each string ended by a zero byte.
func ParseProcargs(b []byte) (exe string, argv []string, env map[string]string, ok bool) {
	if len(b) < 4 {
		return "", nil, nil, false
	}
	argc := int(binary.LittleEndian.Uint32(b))
	rest := b[4:]
	next := func() (string, bool) {
		i := bytes.IndexByte(rest, 0)
		if i < 0 {
			return "", false
		}
		s := string(rest[:i])
		rest = rest[i+1:]
		return s, true
	}
	if exe, ok = next(); !ok {
		return "", nil, nil, false
	}
	rest = bytes.TrimLeft(rest, "\x00")
	for i := 0; i < argc; i++ {
		a, ok := next()
		if !ok {
			return exe, argv, nil, false
		}
		argv = append(argv, a)
	}
	// an empty string ends the environment; what follows is something else
	if len(rest) > 0 && rest[0] == 0 {
		rest = nil
	} else if i := bytes.Index(rest, []byte{0, 0}); i >= 0 {
		rest = rest[:i]
	}
	return exe, argv, ParseEnviron(rest), true
}

// ParseEnvironUTF16 reads the environment block of Windows. Names are spelled as the variables this
// tool looks for when they differ only in case, since they have none there.
func ParseEnvironUTF16(b []uint16) map[string]string {
	out := map[string]string{}
	for len(b) > 0 {
		i := slices.Index(b, 0)
		if i == 0 {
			break // an empty string ends the block
		}
		if i < 0 {
			i = len(b)
		}
		s := string(utf16.Decode(b[:i]))
		b = b[min(i+1, len(b)):]
		// a name can start with "=", as in "=C:=C:\\dir"
		if k, v, ok := strings.Cut(s[1:], "="); ok {
			out[strings.ToUpper(s[:1]+k)] = v
		}
	}
	return out
}
