//go:build !windows

package main

import "syscall"

func kill(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }

// replace runs a program in the place of this one. It returns only on failure.
func replace(path string, argv, env []string) error { return syscall.Exec(path, argv, env) }

func normalizeEnv(env map[string]string) map[string]string { return env }
