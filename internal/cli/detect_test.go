package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const lostID = "aaaaaaaa-1111-2222-3333-444444444444"

// ordinary is a machine with only ~/.claude.
func ordinary(t *testing.T) *fixture {
	f := newFixture(t)
	f.write(".claude/projects/"+slugOf(f.e.Cwd)+"/"+lostID+".jsonl", `{"type":"user","cwd":"`+f.e.Cwd+`"}`+"\n")
	f.write(".claude.json", `{"oauthAccount":{"emailAddress":"d@example.com","accountUuid":"uuid-d","organizationUuid":"org-d"}}`)
	must(t, os.MkdirAll(f.e.Cwd, 0o755))
	realClaude(t, f)
	return f
}

func TestOrdinaryMachine(t *testing.T) {
	f := ordinary(t)
	f.write(".claude-mem/x", "") // of another tool
	f.run("exec")
	m := envMap(f.execd[0].env)
	delete(m, "CLAUDE_CODE_MULTI_ACCOUNT_CLI_EXEC")
	if len(m) != len(f.e.Vars) {
		t.Errorf("exec changed the environment: %v", m)
	}
	if got := f.configDirOf("run"); got != "" {
		t.Errorf("run set CLAUDE_CONFIG_DIR to %s", got)
	}
	f.ok("which")
	contains(t, f.out.String(), "default (active account")
	f.ok("status")
	contains(t, f.out.String(), "slot: unmanaged", "d@example.com", "default  available")
	if strings.Contains(f.out.String(), "mem") {
		t.Errorf("another tool's directory is listed: %s", f.out)
	}
	f.ok("find", lostID)
	contains(t, f.out.String(), "default:"+lostID)
	f.ok("sessions")
	contains(t, f.out.String(), "default:"+lostID)
	if s := hookContext(t, f, "SessionStart", ""); s != "" {
		t.Errorf("context: %s", s)
	}
}

func TestMachineWithoutClaudeCode(t *testing.T) {
	f := newFixture(t)
	must(t, os.MkdirAll(f.e.Cwd, 0o755))
	realClaude(t, f)
	for _, args := range [][]string{{"status"}, {"status", "--json"}, {"context"}, {"sessions"}, {"which"}} {
		f.ok(args...)
	}
	for _, cmd := range []string{"exec", "run"} { // the first start
		if got := f.configDirOf(cmd); got != "" {
			t.Errorf("%s set CLAUDE_CONFIG_DIR to %s", cmd, got)
		}
	}
	f.refused([]string{"find", lostID}, "not found")
	if entries, _ := os.ReadDir(filepath.Join(f.home, ".claude")); entries != nil {
		t.Errorf("made %v", entries)
	}
}

func TestExecDropsTheOtherLogin(t *testing.T) {
	f := ordinary(t)
	f.e.Vars["CLAUDE_SECURESTORAGE_CONFIG_DIR"] = f.home + "/elsewhere"
	for _, dir := range []string{"", f.home + "/custom"} {
		f.e.Vars["CLAUDE_CONFIG_DIR"] = dir
		f.execd = nil
		f.run("exec")
		if _, set := envMap(f.execd[0].env)["CLAUDE_SECURESTORAGE_CONFIG_DIR"]; set {
			t.Errorf("CLAUDE_CONFIG_DIR %q: every account would use one login", dir)
		}
	}
}

// A session on the login of another directory says nothing about the limits of its own.
func TestStatuslineIgnoresLimitsOfAnotherDirectorysLogin(t *testing.T) {
	f := limitsFixture(t)
	f.e.Vars["CLAUDE_SECURESTORAGE_CONFIG_DIR"] = filepath.Join(f.home, ".claude-work")
	f.e.Stdin = strings.NewReader(limitedPayload("s", 100, 3600))
	if code := f.run("limits", "statusline"); code != 0 || len(limitsOf(t, f, "personal")) != 0 {
		t.Fatalf("code %d: %+v", code, limitsOf(t, f, "personal"))
	}
}

// unnamedFixture has a session in a directory that Claude Code has used and that has no name.
func unnamedFixture(t *testing.T) (*fixture, *[]SpawnSpec) {
	f, _, runs := spawnFixture(t, "org-a", "", nil)
	f.write(".claude-clientA/.claude.json", `{"oauthAccount":{"accountUuid":"uuid-c","organizationUuid":"org-a"}}`)
	p := f.write(".claude-clientA/projects/"+slugOf(f.e.Cwd)+"/"+lostID+".jsonl", `{"type":"user","cwd":"`+f.e.Cwd+`"}`+"\n")
	later := time.Now().Add(time.Hour) // the newest one here
	must(t, os.Chtimes(p, later, later))
	f.e.Spawn = func(s SpawnSpec, started func(int)) (int, bool, error) {
		*runs = append(*runs, s)
		started(777)
		return 0, false, nil
	}
	return f, runs
}

func TestSessionOfAnAccountWithoutAName(t *testing.T) {
	f, runs := unnamedFixture(t)
	for _, args := range [][]string{{"find", lostID}, {"sessions"}} {
		f.ok(args...)
		contains(t, f.out.String(), "~/.claude-clientA:"+lostID+"  ")
	}

	// it can go on where it is, but not move
	f.ok("resume", lostID)
	r := (*runs)[0]
	if !same(envMap(r.Env)["CLAUDE_CONFIG_DIR"], filepath.Join(f.home, ".claude-clientA")) || r.Argv[2] != lostID || !same(r.Dir, f.e.Cwd) {
		t.Errorf("%+v", r)
	}
	f.refused([]string{"resume", lostID, "personal", "--yes"}, "~/.claude-clientA, an account without a name")
	f.refused([]string{"move", lostID, "personal", "--yes"}, "~/.claude-clientA, an account without a name")
	f.refused([]string{"pickup", lostID, "personal"}, "not started") // whose it is cannot be told
	f.ok("pickup", lostID, "personal", "--allow-org-change")

	// continue takes the newest one that can move, and says so
	f.ok("continue", "personal", "--yes")
	contains(t, f.errb.String(), "skipping "+lostID, "~/.claude-clientA")
	contains(t, hookContext(t, f, "SessionStart", f.home+"/.claude-work/projects/-x/id.jsonl"), "~/.claude-clientA", `runs on the account "work"`)
}

func TestSwitchedSlot(t *testing.T) {
	f := bindFixture(t)
	f.write(".claude-work/projects/"+slugOf(f.e.Cwd)+"/"+lostID+".jsonl", "{}\n")
	for _, active := range []string{"work", "personal"} {
		if f.slotName() != active {
			f.ok("use", active)
		}
		if f.run("exec"); f.ranAs() != active {
			t.Errorf("active %s: ran as %s", active, f.ranAs())
		}
		f.ok("sessions") // each directory once, whichever is active
		if n := strings.Count(f.out.String(), lostID); n != 1 {
			t.Errorf("active %s: listed %d times", active, n)
		}
		contains(t, f.out.String(), "work:"+lostID)
	}
}

func TestStatusWithoutDefault(t *testing.T) {
	f := newFixture(t)
	f.account("work", "w@example.com")
	f.ok("status", "--json")
	var doc statusDoc
	must(t, json.Unmarshal(f.out.Bytes(), &doc))
	if len(doc.Accounts) != 1 || doc.Accounts[0].Name != "work" {
		t.Errorf("%+v", doc.Accounts)
	}
}

// Reading needs no place for a copy, so what blocks a move does not block pickup.
func TestPickupWhereAMoveIsBlocked(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", func(int, SpawnSpec) (int, bool) { return 0, false })
	f.write("shared/x", "")
	must(t, os.Symlink(filepath.Join(f.home, "shared"), filepath.Join(f.home, ".claude-personal", "projects")))
	f.refused([]string{"move", id, "personal", "--yes"}, "DESTINATION_BLOCKED")
	f.refused([]string{"pickup", id, "personal"}, "not started") // it then cannot tell whose organization it is
	f.ok("pickup", id, "personal", "--allow-org-change")
	if len(*runs) != 1 {
		t.Errorf("%d runs", len(*runs))
	}
}
