package proc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

const childVar = "CCMA_TEST_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childVar) != "" { // the child of TestSystem: waits until its stdin closes
		_, _ = os.Stdout.WriteString("up\n")
		_, _ = os.Stdin.Read(make([]byte, 1))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestSystem runs on the real process table of whatever system the tests run on.
func TestSystem(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), ".claude-é work")
	c := exec.Command(exe)
	c.Args = []string{"claude", "a b", `q"uote`}
	c.Env = append(os.Environ(), childVar+"=1", "CLAUDE_CONFIG_DIR="+dir)
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); _ = c.Wait() }()
	if _, err := out.Read(make([]byte, 3)); err != nil {
		t.Fatal(err)
	}
	table := New()
	ps, err := table.List()
	if err != nil {
		t.Fatal(err)
	}
	var child *Proc
	for i := range ps {
		if ps[i].PID == c.Process.Pid {
			child = &ps[i]
		}
	}
	if child == nil {
		t.Fatalf("the child is not among %d processes", len(ps))
	}
	if child.PPID != os.Getpid() || !IsClaude(*child) || len(child.Argv) != 3 || child.Argv[1] != "a b" || child.Argv[2] != `q"uote` {
		t.Errorf("child %+v", child)
	}
	if filepath.Base(child.Exe) != filepath.Base(exe) {
		t.Errorf("exe %q, want %q", child.Exe, exe)
	}
	env, err := table.Environ(child.PID)
	if err != nil || env["CLAUDE_CONFIG_DIR"] != dir {
		t.Errorf("CLAUDE_CONFIG_DIR %q, %v", env["CLAUDE_CONFIG_DIR"], err)
	}
	// the chain of parents ends at 1 on every system
	pid := child.PID
	for steps := 0; pid != 1; steps++ {
		next, err := table.(Parenter).Parent(pid)
		if err != nil || steps > 1000 {
			t.Fatalf("parent of %d: %v", pid, err)
		}
		if steps == 0 && next != os.Getpid() {
			t.Fatalf("parent of the child is %d, want %d", next, os.Getpid())
		}
		pid = next
	}
}

func TestParseProcargs(t *testing.T) {
	b := []byte("\x02\x00\x00\x00/opt/claude\x00\x00\x00\x00claude\x00-p\x00A=1\x00CLAUDE_CONFIG_DIR=/x y\x00\x00ptr_munge=1\x00")
	exe, argv, env, ok := ParseProcargs(b)
	if !ok || exe != "/opt/claude" || len(argv) != 2 || argv[1] != "-p" || len(env) != 2 || env["CLAUDE_CONFIG_DIR"] != "/x y" {
		t.Errorf("%q %q %q %v", exe, argv, env, ok)
	}
	// an environment that was left out is empty, not what follows it
	i := bytes.Index(b, []byte("A=1"))
	if _, _, env, ok := ParseProcargs(append(b[:i:i], "\x00ptr_munge=1\x00"...)); !ok || len(env) != 0 {
		t.Errorf("%q %v", env, ok)
	}
	for _, bad := range []string{"", "\x02\x00\x00\x00/x", "\x02\x00\x00\x00/x\x00claude\x00"} {
		if _, _, _, ok := ParseProcargs([]byte(bad)); ok {
			t.Errorf("%q must not parse", bad)
		}
	}
}

func TestParseEnvironUTF16(t *testing.T) {
	env := ParseEnvironUTF16(utf16.Encode([]rune("=C:=C:\\x\x00Path=a;b\x00Claude_Config_Dir=C:\\é\x00\x00junk=1\x00")))
	if len(env) != 3 || env["PATH"] != "a;b" || env["CLAUDE_CONFIG_DIR"] != `C:\é` {
		t.Errorf("%q", env)
	}
}

func TestIsClaudeOnWindows(t *testing.T) {
	for arg, want := range map[string]bool{"claude.exe": true, "Claude.EXE": true, "claude.exe.bak": false, "claudex.exe": false} {
		if got := IsClaude(Proc{Argv: []string{arg}}); got != want {
			t.Errorf("%s: %v", arg, got)
		}
	}
}
