package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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
	f.ok("pickup", id, "personal")
	if strings.Contains(f.out.String(), "organization") {
		t.Errorf("asked: %s", f.out)
	}
	if len(*runs) != 1 {
		t.Errorf("%d runs", len(*runs))
	}
}

// lock makes a directory unreadable until the test ends.
func lock(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory that cannot be read")
	}
	must(t, os.Chmod(dir, mode))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

func (f *fixture) starts(args ...string) {
	f.t.Helper()
	f.execd = nil
	if f.run(args...); len(f.execd) != 1 {
		f.t.Fatalf("%v started nothing: %s", args, f.errb)
	}
}

// Whether an account that cannot be read claims the directory is not known, so no other one is started.
func TestAccountThatMayClaimTheDirectory(t *testing.T) {
	for _, slot := range []bool{false, true} {
		var f *fixture
		if slot {
			f = bindFixture(t) // work is active
		} else {
			f = ordinary(t)
			f.account("personal", "p@example.com")
		}
		f.ok("claim", "personal")
		other := map[bool]string{false: "default", true: "work"}[slot]
		dir := filepath.Join(f.home, ".claude-personal")
		lock(t, dir, 0)
		for _, cmd := range []string{"exec", "run", "which"} {
			f.refused([]string{cmd}, "personal (~/.claude-personal) cannot be read", "may be the account for this directory",
				"make ~/.claude-personal readable, or remove it", "`ccma claim "+other+" ~`", "`ccma run "+other+"`")
		}
		if len(f.execd) != 0 {
			t.Fatalf("slot %v: started %v", slot, f.execd)
		}
		f.refused([]string{"run", "personal"}, "personal")

		// naming an account, or an account that claims a nearer directory, leaves nothing open
		f.starts("run", other)
		f.ok("claim", other, "~") // as the message says, also where the shell leaves the ~
		f.starts("exec")
		f.ok("which")
	}
}

// The account in the advice is one that can be started: not a ~/.claude that nobody has used.
func TestAdviceNamesAnAccountThatStarts(t *testing.T) {
	f := newFixture(t)
	must(t, os.MkdirAll(f.e.Cwd, 0o755))
	realClaude(t, f)
	f.account("work", "w@example.com")
	mem := filepath.Join(f.home, ".claude-mem")
	must(t, os.Mkdir(mem, 0o755))
	lock(t, mem, 0)
	f.refused([]string{"exec"}, "mem (~/.claude-mem)", "`ccma claim work ~`", "`ccma run work`")
	must(t, os.RemoveAll(filepath.Join(f.home, ".claude-work")))
	f.refused([]string{"exec"}, "make ~/.claude-mem readable")
	if s := f.errb.String(); strings.Contains(s, "ccma claim") || strings.Contains(s, "ccma run") {
		t.Errorf("no account can be started: %s", s)
	}
}

// The link of a deleted account claims nothing. When its drive may be missing, nobody knows what it claims.
func TestAccountThatIsGone(t *testing.T) {
	f := ordinary(t)
	link := filepath.Join(f.home, ".claude-old")
	must(t, os.Symlink(filepath.Join(f.home, "away"), link))
	for _, cmd := range []string{"exec", "run", "which"} {
		if cmd == "which" {
			f.ok(cmd)
		} else {
			f.starts(cmd)
		}
		if s := f.errb.String(); strings.Contains(s, ".claude-old") {
			t.Errorf("%s: %s", cmd, s)
		}
	}
	must(t, os.Remove(link))
	must(t, os.Symlink(filepath.Join(f.home, "drive", "claude", "old"), link))
	for _, cmd := range []string{"exec", "run", "which"} {
		f.refused([]string{cmd}, "~/.claude-old", "mount")
	}
}

func TestNewerCopyInAnAccountWithoutAName(t *testing.T) {
	copyToo := func(f *fixture, dir string) {
		f.write(dir+"/projects/"+slugOf(f.e.Cwd)+"/"+lostID+".jsonl", `{"type":"user","cwd":"`+f.e.Cwd+`"}`+"\n")
	}
	moved := func(f *fixture) bool {
		_, err := os.Stat(filepath.Join(f.home, ".claude-personal", "projects", slugOf(f.e.Cwd), lostID+".jsonl"))
		return err == nil
	}
	for _, args := range [][]string{{"move", lostID, "personal"}, {"continue", "personal"}} {
		t.Run(args[0], func(t *testing.T) {
			f, _ := unnamedFixture(t)
			copyToo(f, ".claude-work")
			older := time.Now().Add(30 * time.Minute) // newer than the other session here
			must(t, os.Chtimes(filepath.Join(f.home, ".claude-work", "projects", slugOf(f.e.Cwd), lostID+".jsonl"), older, older))

			f.refused(append(args, "--yes", "--allow-org-change"), "newer", "~/.claude-clientA", "work:"+lostID)
			f.e.Stdin = strings.NewReader("n\n")
			f.refused(append(args, "--allow-org-change"), "newer")
			if moved(f) {
				t.Fatal("moved the older copy")
			}
			f.e.Stdin = strings.NewReader("y\n")
			f.ok(append(args, "--allow-org-change")...)
			if !moved(f) {
				t.Error("not moved after yes")
			}
		})
	}

	// naming the account is the answer, and the newer copy is still mentioned
	f, _ := unnamedFixture(t)
	copyToo(f, ".claude-work")
	f.ok("move", "work:"+lostID, "personal", "--yes", "--allow-org-change")
	contains(t, f.errb.String(), "newer", "~/.claude-clientA")

	// the account can be given by its login too
	f, _ = unnamedFixture(t)
	copyToo(f, ".claude-work")
	latest := time.Now().Add(2 * time.Hour)
	transcript := filepath.Join(f.home, ".claude-work", "projects", slugOf(f.e.Cwd), lostID+".jsonl")
	must(t, os.Chtimes(transcript, latest, latest))
	f.signIn("work", acctA, orgA)
	f.ok("move", acctA+":"+lostID, "personal", "--yes", "--allow-org-change")
	if s := f.errb.String(); strings.Contains(s, "newer") {
		t.Error(s)
	}

	// an older copy there changes nothing
	f, _ = unnamedFixture(t)
	copyToo(f, ".claude-work")
	transcript = filepath.Join(f.home, ".claude-work", "projects", slugOf(f.e.Cwd), lostID+".jsonl")
	must(t, os.Chtimes(transcript, latest, latest))
	f.ok("move", lostID, "personal", "--yes", "--allow-org-change")
	if s := f.errb.String(); strings.Contains(s, "newer") {
		t.Error(s)
	}
}

// which says what exec does: it drops the variable, and an API key stays.
func TestWhichAgreesWithExec(t *testing.T) {
	for _, dir := range []string{"", "custom"} {
		f := ordinary(t)
		if dir != "" {
			f.write(dir+"/.claude.json", "{}")
			f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, dir)
		}
		f.e.Vars["CLAUDE_SECURESTORAGE_CONFIG_DIR"] = f.home + "/elsewhere"
		f.ok("which")
		if s := f.out.String(); strings.Contains(s, "replaced") {
			t.Errorf("%q: %s", dir, s)
		}
		contains(t, f.out.String(), "CLAUDE_SECURESTORAGE_CONFIG_DIR is not passed on")
		f.e.Vars["ANTHROPIC_API_KEY"] = "x"
		f.ok("which")
		contains(t, f.out.String(), "the login is replaced by ANTHROPIC_API_KEY")
		if strings.Contains(f.out.String(), "by ANTHROPIC_API_KEY, ") {
			t.Error(f.out)
		}
	}
}

// What cannot be listed is a problem to report, and no reason to hide the rest.
func TestDirectoryThatCannotBeListed(t *testing.T) {
	status := func(f *fixture) statusDoc {
		t.Helper()
		f.ok("status", "--json")
		var doc statusDoc
		must(t, json.Unmarshal(f.out.Bytes(), &doc))
		return doc
	}
	t.Run("home", func(t *testing.T) {
		f := ordinary(t)
		f.account("work", "w@example.com")
		if doc := status(f); len(doc.Problems) != 0 || len(doc.Homes) != 2 {
			t.Fatalf("%+v", doc)
		}
		lock(t, f.home, 0o100)
		f.ok("status")
		contains(t, f.out.String(), "d@example.com", "default  available")
		contains(t, f.errb.String(), "problem: "+f.home+" cannot be listed")
		if doc := status(f); len(doc.Problems) != 1 || len(doc.Homes) != 1 || len(doc.Logins) != 1 || len(doc.Accounts) != 1 {
			t.Errorf("%+v", doc)
		}
		// an account that cannot be seen may claim the directory, unless one is named
		f.refused([]string{"exec"}, "IO_ERROR", "make "+f.home+" readable", "`ccma run default`")
		f.refused([]string{"run"}, "IO_ERROR", "make "+f.home+" readable", "`ccma run default`")
		f.starts("run", "work")
		f.starts("run", "default")
		f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, ".claude-work")
		f.starts("exec")
	})
	t.Run("homes", func(t *testing.T) {
		f := managedFixture(t)
		homes := filepath.Dir(f.dir("work"))
		before := status(f)
		lock(t, homes, 0o100)
		f.ok("status")
		contains(t, f.out.String(), "work", "personal")
		contains(t, f.errb.String(), "homes cannot be listed")
		if doc := status(f); len(doc.Problems) != 1 || len(doc.Homes) != len(before.Homes) || len(doc.Logins) != len(before.Logins) {
			t.Errorf("%+v", doc)
		}
		// that directory holds no names, so nothing is open
		f.ok("claim", "work")
		f.starts("exec")
		f.starts("run", "personal")
	})
}
