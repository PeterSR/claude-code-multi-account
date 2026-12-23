// Package cli implements the commands of claude-code-multi-account. Everything it touches comes in through [Env], so tests
// can run every command against a temporary home and a fake process table.
package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"syscall"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"

	"github.com/PeterSR/claude-code-multi-account/internal/proc"
)

// RunSpec describes a child process started by `limits statusline`.
type RunSpec struct {
	Path   string
	Args   []string // without argv[0]
	Env    []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Mover performs `ccma move` (spec B8). Nil means the spec library (libMover); tests may fake it.
type Mover interface {
	Move(e *Env, ref ma.SessionRef, target string, yes, allowOrgChange bool) int
}

// Env is the whole outside world of the commands.
type Env struct {
	Home     string
	Cwd      string
	Platform string
	// Vars is the environment of this process.
	Vars   map[string]string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Interactive says whether prompts may be asked of a person.
	Interactive bool
	// Terminal says whether stdin and stdout are both terminals, so an interactive claude can run.
	Terminal bool

	Procs    proc.Table
	LibProcs ma.ProcessTable
	FS       ma.FS
	Clock    ma.Clock
	Sleep    func(time.Duration)
	// Signal sends a signal. Tests record instead of sending.
	Signal func(pid int, sig syscall.Signal) error
	// Exec replaces the process. It returns only on failure.
	Exec func(path string, argv, env []string) error
	// Spawn runs claude as a child with the inherited terminal. started gets its pid. signaled is
	// true when it, or this process, was stopped by a signal.
	Spawn func(s SpawnSpec, started func(pid int)) (code int, signaled bool, err error)
	// Run runs a child process to completion.
	Run func(RunSpec) error
	// Pid is the pid of this process and Executable the path of this binary.
	Pid        int
	Executable string

	Mover Mover

	// agreed are the unreadable session records that the user has said to go past, by session id and path.
	agreed map[string]bool

	// StopTimeout and StopPoll bound the wait after SIGTERM (defaults 30 s and 500 ms).
	StopTimeout time.Duration
	StopPoll    time.Duration
}

// Inputs builds the library inputs.
func (e *Env) Inputs() ma.Inputs {
	return ma.Inputs{
		Env: e.Vars, Cwd: e.Cwd, Home: e.Home, Platform: e.Platform,
		FS: e.FS, Clock: e.Clock, Processes: e.LibProcs, LockWait: 2 * time.Second,
	}
}

func (e *Env) printf(format string, a ...any) { fmt.Fprintf(e.Stdout, format+"\n", a...) }
func (e *Env) errorf(format string, a ...any) { fmt.Fprintf(e.Stderr, format+"\n", a...) }

// hints say what to do about an error of the library that has a command for it.
var hints = map[string]string{
	ma.CodeHomeNotManaged: "`ccma move-home <account>` gives it a fixed place. Then it can be renamed and have several names.",
	ma.CodeLoginMismatch:  "Sign in to the right one with `ccma run <account>`, or accept this one with `ccma confirm <account>`.",
	ma.CodeAliasConflict: "A name file and another directory have the same name. Rename the directory, or delete the file of that name in " +
		"~/.local/share/claude-code-multi-account/aliases.",
	ma.CodeConfigDirRedirected: "`ccma run <account> -- --resume <session-id>`, in the directory of the session, resumes one that is there.",
	ma.CodeSlotState:           "`ccma use <account>` makes ~/.claude link straight to the account.",
}

// fail prints an error and returns exit code 1.
func (e *Env) fail(err error) int {
	if s, ok := err.(*stopped); ok {
		e.errorf("error: %s (%s)", s.err.Message, s.err.Code)
		for _, l := range s.lines {
			e.errorf("%s", l)
		}
		return 1
	}
	if le, ok := err.(*ma.Error); ok && le.Code != "" {
		at := ""
		if le.Path != "" && !strings.Contains(le.Message, le.Path) {
			at = ": " + le.Path
		}
		e.errorf("error: %s (%s)%s", le.Message, le.Code, at)
		if hint := hints[le.Code]; hint != "" {
			e.errorf("%s", hint)
		}
	} else {
		e.errorf("error: %v", err)
	}
	return 1
}

// environ returns an environment as KEY=VALUE, sorted.
func environ(vars map[string]string) []string {
	out := make([]string, 0, len(vars))
	for k, v := range vars {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// confirm asks a yes or no question. yes answers it without asking; a non-interactive session
// answers no.
func (e *Env) confirm(question string, yes bool) bool {
	if yes {
		return true
	}
	if !e.Interactive {
		return false
	}
	fmt.Fprintf(e.Stdout, "%s [y/N] ", question)
	line := readLine(e.Stdin)
	return line == "y" || line == "Y" || line == "yes"
}

// readLine reads one line byte by byte so no input is consumed past it.
func readLine(r io.Reader) string {
	var buf []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				break
			}
			buf = append(buf, b[0])
		}
		if err != nil {
			break
		}
	}
	return string(buf)
}
