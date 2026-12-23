package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResumeWhereItIs(t *testing.T) {
	for _, bare := range []bool{true, false} {
		f, id, runs := spawnFixture(t, "org-b", "", func(int, SpawnSpec) (int, bool) { return 0, false })
		ref := id
		if !bare {
			ref = "work:" + id
		}
		f.write(".claude-work/.claude.json", `{"oauthAccount":{"accountUuid":"uuid-w","organizationUuid":"org-a"}}`)
		f.e.Cwd = f.home
		if f.run("resume", ref, "--", "--model", "opus") != 0 || len(*runs) != 1 {
			t.Fatalf("%s%s", f.out, f.errb)
		}
		r := (*runs)[0]
		if got := strings.Join(r.Argv[1:], " "); got != "--resume "+id+" --model opus" || !same(r.Dir, filepath.Join(f.home, "proj")) {
			t.Errorf("%q in %q", got, r.Dir)
		}
		if envMap(r.Env)["CLAUDE_CODE_MULTI_ACCOUNT"] != "work" {
			t.Error("wrong account")
		}
		if _, err := os.Stat(f.home + "/.claude-personal/projects"); err == nil {
			t.Error("moved")
		}
	}
}

func TestResumeOnAnotherAccount(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", func(int, SpawnSpec) (int, bool) { return 0, false })
	for range 2 { // the second time the newest copy may be either one, and both must work
		if f.run("resume", id, "personal", "--yes") != 0 {
			t.Fatalf("%s%s", f.out, f.errb)
		}
		r := (*runs)[len(*runs)-1]
		if envMap(r.Env)["CLAUDE_CODE_MULTI_ACCOUNT"] != "personal" || r.Argv[1] != "--resume" || r.Argv[2] != id {
			t.Errorf("%v", r.Argv)
		}
	}
	f, id, runs = spawnFixture(t, "org-b", "n\n", func(int, SpawnSpec) (int, bool) { return 0, false })
	if f.run("resume", id, "personal", "--yes") != 1 || len(*runs) != 0 {
		t.Error("another organization without consent")
	}
}

func TestResumeRefusesLiveAndPickupDoesNot(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", func(int, SpawnSpec) (int, bool) { return 0, false })
	f.e.LibProcs = libTable{live: map[int]string{4242: "1"}}
	f.write(".claude-work/sessions/4242.json", `{"pid":4242,"sessionId":"`+id+`","procStart":"1"}`)
	if f.run("resume", id) != 1 || len(*runs) != 0 {
		t.Error("resumed a running session")
	}
	if f.run("pickup", id, "personal") != 0 || len(*runs) != 1 {
		t.Fatalf("%s%s", f.out, f.errb)
	}
	contains(t, (*runs)[0].Argv[1], "still running")
}

func TestPickup(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-b", "n\ny\n", func(int, SpawnSpec) (int, bool) { return 0, false })
	if f.run("pickup", id, "personal") != 1 || len(*runs) != 0 {
		t.Error("started without consent")
	}
	contains(t, f.out.String(), "another organization")
	if f.run("pickup", id, "personal", "--", "--model", "opus") != 0 || len(*runs) != 1 {
		t.Fatalf("%s%s", f.out, f.errb)
	}
	r := (*runs)[0]
	contains(t, r.Argv[1], f.home+"/.claude-work/projects/", id+".jsonl", "It worked in "+f.home+"/proj")
	if strings.Join(r.Argv[2:], " ") != "--model opus" || r.Dir != "" || envMap(r.Env)["CLAUDE_CODE_MULTI_ACCOUNT"] != "personal" {
		t.Errorf("%v in %q", r.Argv, r.Dir)
	}
	if _, err := os.Stat(f.home + "/.claude-personal/projects"); err == nil {
		t.Error("copied")
	}
	// the same account needs no question
	if f.run("pickup", "work:"+id, "work") != 0 || strings.Contains(f.out.String(), "organization") {
		t.Errorf("%s%s", f.out, f.errb)
	}
}

func TestResumeAndPickupNeedATerminal(t *testing.T) {
	f, id := moveFixture(t, "org-a")
	if f.run("resume", id) != 1 || f.run("pickup", id) != 1 || f.run("resume") != 2 || f.run("pickup") != 2 {
		t.Error("exit codes")
	}
}
