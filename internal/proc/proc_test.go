package proc

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseStatPPID(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"123 (claude) S 77 123 123 0 -1 4194560 1 0 0 0", 77, true},
		{"123 (a b) c) R 5 1 1", 5, true},
		{"123 (x)", 0, false},
		{"garbage", 0, false},
		{"1 (x) S notanumber", 0, false},
	}
	for _, c := range cases {
		got, ok := ParseStatPPID(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: got %d,%v want %d,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseCmdlineAndEnviron(t *testing.T) {
	got := ParseCmdline([]byte("claude\x00--resume\x00abc\x00"))
	if len(got) != 3 || got[0] != "claude" || got[2] != "abc" {
		t.Fatalf("cmdline %q", got)
	}
	if ParseCmdline(nil) != nil {
		t.Fatal("empty cmdline should be nil")
	}
	env := ParseEnviron([]byte("A=1\x00EMPTY=\x00B=x=y\x00junk\x00"))
	if env["A"] != "1" || env["B"] != "x=y" {
		t.Fatalf("env %v", env)
	}
	if v, ok := env["EMPTY"]; !ok || v != "" {
		t.Fatal("empty value must be kept")
	}
	if _, ok := env["junk"]; ok {
		t.Fatal("entry without = must be dropped")
	}
}

func TestIsClaude(t *testing.T) {
	cases := []struct {
		p    Proc
		want bool
	}{
		{Proc{Argv: []string{"claude", "--resume"}}, true},
		{Proc{Argv: []string{"/home/u/.local/bin/claude"}}, true},
		{Proc{Argv: []string{"2.1.353"}, Exe: "/home/u/.local/share/claude/versions/2.1.353"}, true},
		{Proc{Argv: []string{"node", "/x/node_modules/@anthropic-ai/claude-code/cli.js"}}, true},
		{Proc{Argv: []string{"bash"}, Exe: "/usr/bin/bash"}, false},
		{Proc{Argv: []string{"claude-helper"}}, false},
		{Proc{}, false},
	}
	for i, c := range cases {
		if got := IsClaude(c.p); got != c.want {
			t.Errorf("case %d: got %v", i, got)
		}
	}
}

func TestLinuxFixture(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a /proc fixture needs files with an owner")
	}
	root := t.TempDir()
	mk := func(pid, stat, cmd, env string) {
		d := filepath.Join(root, pid)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(d, "stat"), []byte(stat), 0o644)
		os.WriteFile(filepath.Join(d, "cmdline"), []byte(cmd), 0o644)
		os.WriteFile(filepath.Join(d, "environ"), []byte(env), 0o644)
		os.Symlink("/opt/claude/versions/9", filepath.Join(d, "exe"))
	}
	mk("10", "10 (claude) S 4 1 1 0", "claude\x00", "CLAUDE_CONFIG_DIR=/h/.claude-a\x00")
	mk("11", "11 (sh) S 10 1 1 0", "sh\x00-c\x00x\x00", "")
	os.MkdirAll(filepath.Join(root, "self"), 0o755) // not numeric
	os.MkdirAll(filepath.Join(root, "12"), 0o755)   // no stat: skipped
	l := &Linux{Root: root, UID: os.Getuid()}
	ps, err := l.List()
	if err != nil || len(ps) != 2 {
		t.Fatalf("list: %v %v", ps, err)
	}
	if ps[0].PID != 10 && ps[1].PID != 10 {
		t.Fatal("pid 10 missing")
	}
	for _, p := range ps {
		if p.PID == 10 && (p.PPID != 4 || p.Exe != "/opt/claude/versions/9" || !IsClaude(p)) {
			t.Fatalf("bad proc %+v", p)
		}
	}
	env, err := l.Environ(10)
	if err != nil || env["CLAUDE_CONFIG_DIR"] != "/h/.claude-a" {
		t.Fatalf("environ %v %v", env, err)
	}
	if _, err := l.Environ(999); err == nil {
		t.Fatal("expected error for a missing process")
	}
	other := &Linux{Root: root, UID: os.Getuid() + 1}
	if ps, _ := other.List(); len(ps) != 0 {
		t.Fatal("uid filter must drop foreign processes")
	}
}

func TestIsClaudeNodeCLI(t *testing.T) {
	cases := []struct {
		argv []string
		want bool
	}{
		{[]string{"node", "/x/node_modules/@anthropic-ai/claude-code/cli.js"}, true},
		{[]string{"/usr/bin/node22", "--flag", "/x/@anthropic-ai/claude-code/cli.mjs", "-p"}, true},
		{[]string{"nodejs", "/x/@anthropic-ai/claude-code/cli.js"}, true},
		{[]string{"bun", "/x/@anthropic-ai/claude-agent-sdk/cli.js"}, true},
		{[]string{"vim", "/x/@anthropic-ai/claude-code/cli.js"}, false},
		{[]string{"grep", "@anthropic-ai/claude-code"}, false},
		{[]string{"nodemon", "/x/@anthropic-ai/claude-code/cli.js"}, false},
		{[]string{"node", "/x/@anthropic-ai/claude-code/readme.md"}, false},
		{[]string{"node", "/x/other/cli.js"}, false},
	}
	for i, c := range cases {
		if got := IsClaude(Proc{Argv: c.argv}); got != c.want {
			t.Errorf("case %d %v: got %v", i, c.argv, got)
		}
	}
}

func TestLinuxParentUnfiltered(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "7"), 0o755)
	os.WriteFile(filepath.Join(root, "7", "stat"), []byte("7 (x y) S 3 1"), 0o644)
	l := &Linux{Root: root, UID: os.Getuid() + 1} // would filter 7 out of List
	if pp, err := l.Parent(7); err != nil || pp != 3 {
		t.Fatalf("%d %v", pp, err)
	}
	if _, err := l.Parent(8); err == nil {
		t.Fatal("missing pid must error")
	}
}
