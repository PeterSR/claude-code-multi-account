package proc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// Linux reads a /proc style directory. Root is "/proc" for real use; tests point it at a fixture.
type Linux struct {
	Root string
	// UID restricts List to processes owned by this user. A negative value disables the filter.
	UID int
}

// NewLinux returns the real /proc table for the current user.
func NewLinux() *Linux { return &Linux{Root: "/proc", UID: os.Getuid()} }

// List implements Table.
func (l *Linux) List() ([]Proc, error) {
	ents, err := os.ReadDir(l.Root)
	if err != nil {
		return nil, err
	}
	var out []Proc
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid < 1 {
			continue
		}
		dir := filepath.Join(l.Root, e.Name())
		fi, err := os.Stat(dir)
		if err != nil {
			continue
		}
		if l.UID >= 0 {
			st, ok := fi.Sys().(*syscall.Stat_t)
			if !ok || int(st.Uid) != l.UID {
				continue
			}
		}
		stat, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			continue
		}
		ppid, ok := ParseStatPPID(string(stat))
		if !ok {
			continue
		}
		cmd, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
		exe, _ := os.Readlink(filepath.Join(dir, "exe"))
		out = append(out, Proc{PID: pid, PPID: ppid, Argv: ParseCmdline(cmd), Exe: exe})
	}
	return out, nil
}

// Environ implements Table.
func (l *Linux) Environ(pid int) (map[string]string, error) {
	b, err := os.ReadFile(filepath.Join(l.Root, strconv.Itoa(pid), "environ"))
	if err != nil {
		return nil, fmt.Errorf("environ of %d: %w", pid, err)
	}
	return ParseEnviron(b), nil
}

// Parent implements Parenter: it reads /proc/<pid>/stat whatever the owner of the process.
func (l *Linux) Parent(pid int) (int, error) {
	b, err := os.ReadFile(filepath.Join(l.Root, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, fmt.Errorf("stat of %d: %w", pid, err)
	}
	pp, ok := ParseStatPPID(string(b))
	if !ok {
		return 0, fmt.Errorf("stat of %d: cannot parse the parent", pid)
	}
	return pp, nil
}
