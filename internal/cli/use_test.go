package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func useFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.account("work", "w@example.com")
	f.account("personal", "p@example.com")
	f.managed("work")
	return f
}

func TestUseNoProcesses(t *testing.T) {
	f := useFixture(t)
	if code := f.run("use", "personal"); code != 0 {
		t.Fatalf("code %d: %s", code, f.errb)
	}
	if got := f.slotName(); got != "personal" {
		t.Fatalf("slot %s", got)
	}
	contains(t, f.out.String(), "personal")
	if code := f.run("use", "personal"); code != 0 || !strings.Contains(f.out.String(), "already active") {
		t.Fatalf("second use: %d %s", code, f.out)
	}
}

func TestUseRejectsBadTargets(t *testing.T) {
	f := useFixture(t)
	for _, a := range []string{"default", "nope", "../x"} {
		if code := f.run("use", a); code != 1 {
			t.Errorf("%s: code %d", a, code)
		}
	}
	if f.slotName() != "work" {
		t.Fatal("slot changed")
	}
}

func TestUseRefusesUnmanaged(t *testing.T) {
	f := newFixture(t)
	f.account("work", "w@example.com")
	if code := f.run("use", "work"); code != 1 || !strings.Contains(f.errb.String(), "setup") {
		t.Fatalf("%d %s", code, f.errb)
	}
}

func TestUseBlockerRefusesWithoutStop(t *testing.T) {
	f := useFixture(t)
	f.table.add(300, 1, "claude", map[string]string{})
	if code := f.run("use", "personal"); code != 1 {
		t.Fatalf("code %d", code)
	}
	if len(f.table.signals) != 0 {
		t.Fatalf("signalled without --stop: %v", f.table.signals)
	}
	contains(t, f.errb.String(), "pid 300", "--stop")
	if f.slotName() != "work" {
		t.Fatal("slot changed")
	}
}

func TestUseInteractivePromptYes(t *testing.T) {
	f := useFixture(t)
	f.e.Interactive = true
	f.e.Stdin = strings.NewReader("y\n")
	f.table.add(300, 1, "claude", map[string]string{})
	if code := f.run("use", "personal"); code != 0 {
		t.Fatalf("code %d %s", code, f.errb)
	}
	if got := strings.Join(f.table.signals, ","); got != "terminated:300" {
		t.Fatalf("signals %s", got)
	}
}

func TestUseInteractivePromptNo(t *testing.T) {
	f := useFixture(t)
	f.e.Interactive = true
	f.e.Stdin = strings.NewReader("n\n")
	f.table.add(300, 1, "claude", map[string]string{})
	if code := f.run("use", "personal"); code != 1 || len(f.table.signals) != 0 {
		t.Fatalf("code %d signals %v", code, f.table.signals)
	}
}

func TestUseYesAloneDoesNotStop(t *testing.T) {
	f := useFixture(t)
	f.table.add(300, 1, "claude", map[string]string{})
	if code := f.run("use", "personal", "--yes"); code != 1 || len(f.table.signals) != 0 {
		t.Fatalf("code %d signals %v", code, f.table.signals)
	}
}

func TestUseStopTerminatesAndReportsResume(t *testing.T) {
	f := useFixture(t)
	sid := "11111111-2222-3333-4444-555555555555"
	cwd := filepath.Join(f.home, "proj")
	f.write(".claude-work/sessions/300.json", `{"pid":300,"sessionId":"`+sid+`"}`)
	slug := slugOf(cwd)
	f.write(".claude-work/projects/"+slug+"/"+sid+".jsonl", `{"cwd":"`+cwd+`","type":"user"}`+"\n")
	f.table.add(300, 1, "claude", map[string]string{})
	f.table.add(301, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": f.home + "/.claude-personal"}) // pinned: untouched
	if code := f.run("use", "personal", "--stop"); code != 0 {
		t.Fatalf("code %d: %s", code, f.errb)
	}
	if got := strings.Join(f.table.signals, ","); got != "terminated:300" {
		t.Fatalf("signals %s", got)
	}
	contains(t, f.out.String(), "work:"+sid, "claude --resume "+sid, "ccma move work:"+sid)
	if f.slotName() != "personal" {
		t.Fatal("not switched")
	}
}

func TestUseStubbornBlockerNeverKilled(t *testing.T) {
	f := useFixture(t)
	f.table.add(300, 1, "claude", map[string]string{})
	f.table.stubborn[300] = true
	before := f.clock.Now()
	if code := f.run("use", "personal", "--stop"); code != 1 {
		t.Fatalf("code %d", code)
	}
	for _, s := range f.table.signals {
		if !strings.HasPrefix(s, "terminated:") {
			t.Fatalf("non-TERM signal %s", s)
		}
	}
	if waited := f.clock.Now().Sub(before); waited < 30e9 {
		t.Fatalf("gave up after %s, want at least 30s", waited)
	}
	if f.slotName() != "work" {
		t.Fatal("slot changed")
	}
}

func TestUseRespawnedBlockerRefuses(t *testing.T) {
	f := useFixture(t)
	f.table.add(300, 1, "claude", map[string]string{})
	f.table.respawn = &procOf{PID: 301, PPID: 1, Argv: []string{"claude"}}
	f.table.respawnEnv = map[string]string{}
	if code := f.run("use", "personal", "--stop"); code != 1 {
		t.Fatalf("code %d", code)
	}
	contains(t, f.errb.String(), "301")
	if f.slotName() != "work" {
		t.Fatal("slot changed")
	}
}

func TestUseAncestorBlockerRefusesAndIsNeverSignalled(t *testing.T) {
	f := useFixture(t)
	f.table.add(100, 1, "claude", map[string]string{})
	f.table.add(200, 100, "bash", nil)
	f.table.add(5000, 200, "ccma", nil)
	f.table.add(300, 1, "claude", map[string]string{})
	if code := f.run("use", "personal", "--stop"); code != 1 {
		t.Fatalf("code %d", code)
	}
	if len(f.table.signals) != 0 {
		t.Fatalf("signals %v", f.table.signals)
	}
	contains(t, f.errb.String(), "pid 100")
}

func TestUsePinnedAncestorIsFine(t *testing.T) {
	f := useFixture(t)
	f.table.add(100, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": f.home + "/.claude-work"})
	f.table.add(5000, 100, "ccma", nil)
	if code := f.run("use", "personal"); code != 0 {
		t.Fatalf("code %d %s", code, f.errb)
	}
	if len(f.table.signals) != 0 {
		t.Fatal("pinned ancestor must not be signalled")
	}
}

func TestUseExemptsPinnedSessions(t *testing.T) {
	f := useFixture(t)
	f.table.add(301, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": f.home + "/.claude-work"})
	f.e.LibProcs = libTable{live: map[int]string{301: "12345"}}
	f.write(".claude-work/sessions/301.json", `{"pid":301,"sessionId":"s1","pidDomain":"test","procStart":"12345"}`)
	if code := f.run("use", "personal"); code != 0 {
		t.Fatalf("pinned session blocked the switch: %d %s", code, f.errb)
	}
	// without the exemption the library refuses: a live session record of a non-claude-looking pid
	f2 := useFixture(t)
	f2.e.LibProcs = libTable{live: map[int]string{301: "12345"}}
	f2.write(".claude-work/sessions/301.json", `{"pid":301,"sessionId":"s1","pidDomain":"test","procStart":"12345"}`)
	if code := f2.run("use", "personal"); code != 1 {
		t.Fatalf("expected library refusal, got %d", code)
	}
	if _, err := os.Lstat(filepath.Join(f2.home, ".claude")); err != nil {
		t.Fatal(err)
	}
}
