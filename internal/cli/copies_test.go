package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func noRun(int, SpawnSpec) (int, bool) { return 0, false }

// Claude Code refuses a session that another login had last, which is so after a move until the first message.
func TestResumeWhereItWasMovedTo(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	f.ok("move", id, "personal", "--yes")
	f.ok("resume", "personal:"+id)
	if got := strings.Join((*runs)[0].Argv[1:], " "); got != "--resume "+id+" --allow-account-switch" {
		t.Error(got)
	}

	f, id, runs = spawnFixture(t, "org-b", "n\n", noRun)
	f.ok("move", id, "personal", "--allow-org-change")
	f.ok("resume", "personal:"+id) // who agreed to the move is not asked again
	if got := strings.Join((*runs)[0].Argv[1:], " "); got != "--resume "+id+" --allow-account-switch" {
		t.Error(got)
	}
	must(t, os.Remove(filepath.Join(f.home, ".claude-personal/sessions/777.json")))
	f.write(".claude-personal/.claude.json", `{"oauthAccount":{"emailAddress":"c@example.com","accountUuid":"uuid-c","organizationUuid":"org-c"}}`)
	f.refused([]string{"resume", "personal:" + id}, "not started")
	contains(t, f.out.String(), "personal belongs to another organization (org-c)", "sent to (org-a)")
	f.ok("confirm", "personal")
	f.ok("resume", "personal:"+id, "--allow-org-change")
	if len(*runs) != 2 {
		t.Errorf("%d runs", len(*runs))
	}
}

// putCopy writes a second copy of the session of moveFixture, older than that by an hour or newer.
func putCopy(f *fixture, dir, id string, age time.Duration) string {
	p := f.write(dir+"/projects/"+slugOf(f.e.Cwd)+"/"+id+".jsonl", `{"type":"session-owner","accountUuid":"uuid-w","organizationUuid":"org-a"}`+"\n"+
		`{"type":"user","cwd":"`+f.e.Cwd+`"}`+"\n")
	at := time.Now().Add(-age)
	must(f.t, os.Chtimes(p, at, at))
	return p
}

// After a switch the newest copy is in one account and the record of the process in the other.
func TestSessionThatRunsInAnotherAccount(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	f.account("third", "t@example.com")
	putCopy(f, ".claude-third", id, time.Hour)
	f.e.LibProcs = libTable{live: map[int]string{4242: "1"}}
	f.write(".claude-third/sessions/4242.json", `{"pid":4242,"sessionId":"`+id+`","procStart":"1"}`)
	f.refused([]string{"resume", id}, "third:"+id+" is running")
	f.refused([]string{"resume", id, "personal", "--yes"}, "third:"+id+" is running")
	f.refused([]string{"move", "work:" + id, "personal", "--yes"}, "third:"+id+" is running")
	if len(*runs) != 0 {
		t.Error("started")
	}
}

func TestCopyThatCannotBeSeen(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	f.write(".claude/.claude-code-multi-account.json", "{}")
	must(t, os.Symlink(filepath.Join(f.home, "deleted"), filepath.Join(f.home, ".claude-old")))
	f.ok("find", id)
	f.refused([]string{"find", lostID}, "not found in any account") // a deleted account holds nothing
	if f.errb.Len() == 0 {
		t.Fatal("no message")
	}

	f.account("third", "t@example.com")
	lock(t, filepath.Join(f.home, ".claude-third"), 0)
	f.refused([]string{"find", lostID}, "IO_ERROR", ".claude-third")
	f.ok("find", id)
	contains(t, f.errb.String(), "warning: ", "newer copy", "~/.claude-third")
	f.ok("find", "work:"+id)
	if f.errb.Len() != 0 {
		t.Errorf("%s", f.errb)
	}

	f.e.Stdin = strings.NewReader("n\nn\ny\n")
	f.refused([]string{"resume", id}, "~/.claude-third", "work:"+id+" in place of the id")
	f.refused([]string{"move", id, "personal", "--yes"}, "~/.claude-third")
	if len(*runs) != 0 {
		t.Fatal("started")
	}
	f.ok("resume", id)
	f.ok("resume", "work:"+id)
	f.ok("pickup", id, "work")
	contains(t, f.errb.String(), "warning: ", "~/.claude-third")
	f.ok("move", "work:"+id, "personal", "--yes")
}

func TestResumeNeedsTheDirectory(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	must(t, os.Remove(f.e.Cwd))
	f.refused([]string{"resume", id}, "belongs to "+f.e.Cwd, "ccma pickup "+id)

	must(t, os.Mkdir(f.e.Cwd, 0o755))
	f.write(".claude-work/projects/"+slugOf(f.e.Cwd)+"/"+lostID+".jsonl", "{}\n")
	f.ok("resume", lostID) // it is filed under this directory
	here := f.e.Cwd
	f.e.Cwd = f.home
	f.refused([]string{"resume", lostID}, "does not say which directory")
	if len(*runs) != 1 || !same((*runs)[0].Dir, here) {
		t.Errorf("%+v", *runs)
	}
}

// Whose organization a session of an account without a name went to is known, though it cannot move.
func TestPickupFromAnAccountWithoutAName(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	f.write(".claude-clientA/.claude.json", "{}")
	putCopy(f, ".claude-clientA", id, -time.Hour)
	f.ok("pickup", id, "personal")
	if strings.Contains(f.out.String(), "organization") || !strings.Contains((*runs)[0].Argv[1], ".claude-clientA") {
		t.Errorf("%s%v", f.out, (*runs)[0].Argv)
	}
	f.write(".claude-bee/.claude.json", `{"oauthAccount":{"accountUuid":"uuid-b","organizationUuid":"org-b","organizationName":"Bee"}}`)
	f.refused([]string{"pickup", id, "bee"}, "not started")
	contains(t, f.out.String(), "another organization (Bee)", "sent to (org-a)")
}

// Claude Code does not look for sessions in an account whose settings send them elsewhere.
func TestAccountThatSendsItsSessionsElsewhere(t *testing.T) {
	f, id, _ := spawnFixture(t, "org-a", "", noRun)
	f.write(".claude-work/settings.json", `{"env":{"CLAUDE_CONFIG_DIR":"`+f.home+`/elsewhere"}}`)
	f.refused([]string{"resume", "work:" + id}, "sessions are in "+f.home+"/elsewhere", "settings.json", "ccma run <account> -- --resume")
	f.refused([]string{"resume", id}, "settings.json")
	f.ok("find", id) // the file is there all the same
	contains(t, f.out.String(), "work:"+id)
	contains(t, f.errb.String(), "ccma resume cannot take it", "settings.json")

	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	f.write(".claude-personal/settings.json", `{"env":{"CLAUDE_CONFIG_DIR":"`+f.home+`/elsewhere"}}`)
	f.refused([]string{"move", "work:" + id, "personal", "--yes", "--allow-org-change"}, "personal: ", "elsewhere", "nothing was moved")
	f.ok("find", id)
	contains(t, f.errb.String(), "~/.claude-personal/settings.json sends the sessions of its account elsewhere")
	f.write("elsewhere/.claude.json", "{}") // it is looked in when it is an account of its own
	f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, "elsewhere")
	f.ok("resume", id)
	if len(*runs) != 1 {
		t.Errorf("%d runs", len(*runs))
	}
}

// What replaces a login, or nobody being signed in, is what the question says. Without a question it is a warning.
func TestQuestionSaysWhyItCannotBeTold(t *testing.T) {
	key := `{"env":{"ANTHROPIC_API_KEY":"x"}}`
	for name, c := range map[string]struct{ file, content, want string }{
		"key of the target":  {".claude-personal/settings.json", key, "personal may send this conversation to another organization than before: something, such as an API key or CLAUDE_CONFIG_DIR in its settings, replaces its login."},
		"key of the source":  {".claude-work/settings.json", key, "replaces the login of the account it is in"},
		"nobody signed in":   {".claude-personal/.claude.json", "{}", "nobody is signed in there"},
		"old transcript":     {".claude-work/projects/", `{"type":"user","cwd":"CWD"}` + "\n", "does not say everywhere"},
		"other organization": {".claude-personal/.claude.json", `{"oauthAccount":{"accountUuid":"uuid-p","organizationUuid":"org-b","organizationName":"Bee"}}`, "personal belongs to another organization (Bee) than this conversation has been sent to (org-a)."},
	} {
		f, id, runs := spawnFixture(t, "org-a", "", noRun)
		if strings.HasSuffix(c.file, "/") {
			c.file += slugOf(f.e.Cwd) + "/" + id + ".jsonl"
		}
		f.write(c.file, strings.ReplaceAll(c.content, "CWD", f.e.Cwd))
		for _, cmd := range []string{"move", "pickup"} {
			if f.run(cmd, "work:"+id, "personal") != 1 || !strings.Contains(f.out.String(), c.want) {
				t.Errorf("%s, %s: %s%s", name, cmd, f.out, f.errb)
			}
		}
		if len(*runs) != 0 {
			t.Errorf("%s: started", name)
		}
	}

	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	f.write(".claude-work/settings.json", key)
	f.ok("resume", id)
	contains(t, f.errb.String(), "warning: these still override the login: ANTHROPIC_API_KEY")
	if f.out.Len() != 0 || len(*runs) != 1 {
		t.Errorf("asked: %s", f.out)
	}
}

// Somebody else has signed in to the account of the session since, so going on there reaches another organization.
func TestAnotherOrganizationInTheSameAccount(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	f.write(".claude-work/.claude.json", `{"oauthAccount":{"accountUuid":"uuid-x","organizationUuid":"org-x"}}`)
	for _, args := range [][]string{{"resume", id}, {"pickup", id, "work"}} {
		f.refused(args, "not started")
		contains(t, f.out.String(), "work belongs to another organization (org-x)", "sent to (org-a)")
	}
	f.ok("resume", id, "--allow-org-change")
	if len(*runs) != 1 || strings.Join((*runs)[0].Argv[1:], " ") != "--resume "+id+" --allow-account-switch" {
		t.Errorf("%+v", *runs)
	}
}

func TestStatusOfAccountsThatAreAway(t *testing.T) {
	f := ordinary(t)
	must(t, os.Symlink(filepath.Join(f.home, "away"), filepath.Join(f.home, ".claude-old")))
	must(t, os.Symlink(filepath.Join(f.home, "drive", "claude"), filepath.Join(f.home, ".claude-usb")))
	f.ok("status")
	contains(t, f.out.String(), "old  gone, nothing is there", "usb  cannot be read now")
}
