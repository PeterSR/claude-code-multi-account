package proc

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func system() Table { return darwin{uid: os.Getuid()} }

// darwin reads the process table with sysctl.
type darwin struct{ uid int }

func (d darwin) List() ([]Proc, error) {
	ps, err := unix.SysctlKinfoProcSlice("kern.proc.uid", d.uid)
	if err != nil {
		return nil, fmt.Errorf("kern.proc.uid: %w", err)
	}
	var out []Proc
	for _, k := range ps {
		p := Proc{PID: int(k.Proc.P_pid), PPID: int(k.Eproc.Ppid)}
		if p.PID < 1 {
			continue
		}
		if b, err := unix.SysctlRaw("kern.procargs2", p.PID); err == nil {
			p.Exe, p.Argv, _, _ = ParseProcargs(b)
		}
		if len(p.Argv) == 0 { // the arguments cannot be read, but the name can
			p.Argv = []string{unix.ByteSliceToString(k.Proc.P_comm[:])}
		}
		out = append(out, p)
	}
	return out, nil
}

func (darwin) Environ(pid int) (map[string]string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, fmt.Errorf("environment of %d: %w", pid, err)
	}
	_, _, env, ok := ParseProcargs(b)
	// macOS leaves the environment of a protected process out without saying so
	if !ok || len(env) == 0 {
		return nil, fmt.Errorf("environment of %d: %w", pid, errors.ErrUnsupported)
	}
	return env, nil
}

func (darwin) Parent(pid int) (int, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, fmt.Errorf("kern.proc.pid of %d: %w", pid, err)
	}
	return int(k.Eproc.Ppid), nil
}
