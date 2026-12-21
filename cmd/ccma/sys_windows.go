package main

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"github.com/PeterSR/claude-code-multi-account/internal/cli"
)

func kill(int, syscall.Signal) error {
	return errors.New("stopping processes is not supported on Windows")
}

// replace runs a program and exits with its code, since Windows cannot replace a process.
func replace(path string, argv, env []string) error {
	code, _, err := spawn(cli.SpawnSpec{Path: path, Argv: argv, Env: env}, func(int) {})
	if err != nil {
		return err
	}
	os.Exit(code)
	return nil
}

// normalizeEnv spells PATH the way this program looks it up. Windows ignores the case and usually has Path.
func normalizeEnv(env map[string]string) map[string]string {
	for k, v := range env {
		if k != "PATH" && strings.EqualFold(k, "PATH") {
			delete(env, k)
			env["PATH"] = v
		}
	}
	return env
}
