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
		if len(os.Args) > 2 && os.Args[1] == "limits" && os.Args[2] == "statusline" {
			os.Exit(passThrough(os.Args[3:]))
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	self := os.Getpid()
	exe, _ := os.Executable()
	e := &cli.Env{
		Home: in.Home, Cwd: in.Cwd, Platform: in.Platform, Vars: in.Env,
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		Interactive: isTerminal(os.Stdin),
		Terminal:    isTerminal(os.Stdin) && isTerminal(os.Stdout),
		Procs:       proc.NewLinux(), LibProcs: in.Processes, FS: in.FS, Clock: ma.SystemClock{},
		Sleep: time.Sleep,
		// The real signaller refuses pid 1, anything below and this process itself.
		Signal: func(pid int, sig syscall.Signal) error {
			if pid <= 1 || pid == self {
				return fmt.Errorf("refusing to signal pid %d", pid)
			}
			return syscall.Kill(pid, sig)
		},
		Exec:  syscall.Exec,
		Spawn: spawn,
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
	}
	os.Exit(cli.Run(e, os.Args[1:]))
}

// passThrough runs the user's own status line command when this tool cannot set itself up, so a broken
// environment never blanks the status line. It always returns 0.
func passThrough(args []string) int {
	fmt.Fprintln(os.Stderr, "ccma: cannot set up, running the status line command unwrapped")
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		return 0
	}
	path, err := exec.LookPath(args[0])
	if err != nil {
		return 0
	}
	c := exec.Command(path, args[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	_ = c.Run()
	return 0
}
