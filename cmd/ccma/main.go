// Command ccma switches Claude Code accounts stored by the claude-code-multi-account spec.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"

	"github.com/PeterSR/claude-code-multi-account/internal/cli"
	"github.com/PeterSR/claude-code-multi-account/internal/proc"
)

func main() {
	in, err := ma.FromProcess()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	self := os.Getpid()
	exe, _ := os.Executable()
	fi, _ := os.Stdin.Stat()
	e := &cli.Env{
		Home: in.Home, Cwd: in.Cwd, Platform: in.Platform, Vars: in.Env,
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		Interactive: fi != nil && fi.Mode()&os.ModeCharDevice != 0,
		Procs:       proc.NewLinux(), LibProcs: in.Processes, FS: in.FS, Clock: ma.SystemClock{},
		Sleep: time.Sleep,
		// The real signaller refuses pid 1, anything below and this process itself.
		Signal: func(pid int, sig syscall.Signal) error {
			if pid <= 1 || pid == self {
				return fmt.Errorf("refusing to signal pid %d", pid)
			}
			return syscall.Kill(pid, sig)
		},
		Exec: syscall.Exec,
		Run: func(s cli.RunSpec) error {
			path, err := exec.LookPath(s.Path)
			if err != nil {
				return err
			}
			c := exec.Command(path, s.Args...)
			c.Env, c.Stdin, c.Stdout, c.Stderr = s.Env, s.Stdin, s.Stdout, s.Stderr
			return c.Run()
		},
		Pid: self, Executable: exe,
		// Mover is left nil until the library offers spec B8; set it here to enable `ccma move`.
	}
	os.Exit(cli.Run(e, os.Args[1:]))
}
