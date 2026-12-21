package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/PeterSR/claude-code-multi-account/internal/cli"
)

// spawn runs claude in the foreground and waits. The terminal sends SIGINT and SIGQUIT to claude
// itself, so they are ignored here; SIGTERM and SIGHUP are passed on.
func spawn(s cli.SpawnSpec, started func(pid int)) (code int, signaled bool, err error) {
	cmd := exec.Command(s.Path)
	cmd.Args, cmd.Env, cmd.Dir = s.Argv, s.Env, s.Dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		return 127, false, err
	}
	started(cmd.Process.Pid)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var passed syscall.Signal
	for {
		select {
		case sig := <-sigs:
			if sig == syscall.SIGTERM || sig == syscall.SIGHUP {
				passed = sig.(syscall.Signal)
				_ = cmd.Process.Signal(sig)
			}
		case err := <-done:
			if passed != 0 {
				return 128 + int(passed), true, nil
			}
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
					return 128 + int(ws.Signal()), true, nil
				}
				return ee.ExitCode(), false, nil
			}
			if err != nil {
				return 1, false, err
			}
			return 0, false, nil
		}
	}
}
