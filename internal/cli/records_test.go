package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// badRecord is a session record that is there and cannot be read.
func badRecord(t *testing.T, f *fixture, dir string) {
	t.Helper()
	lock(t, f.write(dir+"/sessions/424242.json", "{}"), 0)
}

func TestRecordThatCannotBeReadAsks(t *testing.T) {
	const shown = "~/.claude-work/sessions/424242.json"
	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	badRecord(t, f, ".claude-work")
	for _, args := range [][]string{{"resume", id}, {"resume", "work:" + id, "personal", "--yes"}, {"move", id, "personal", "--yes"},
		{"continue", "personal", "--yes"}} {
		f.e.Stdin = strings.NewReader("n\n")
		f.refused(args, "it cannot be told whether session "+id+" is running", shown, "remove a record", "nothing was started or moved")
		contains(t, f.out.String(), "Go on as if "+id+" is not running? [y/N]")
	}
	f.e.Interactive = false // --yes is no answer either
	f.refused([]string{"move", id, "personal", "--yes", "--allow-org-change"}, shown, "run this in a terminal")
	f.e.Interactive = true
	if len(*runs) != 0 {
		t.Fatal("started")
	}
	if _, err := os.Stat(f.home + "/.claude-personal/projects"); err == nil {
		t.Fatal("moved")
	}

	for _, args := range [][]string{{"resume", id}, {"move", id, "personal", "--yes"}, {"resume", "work:" + id, "personal", "--yes"}} {
		f.e.Stdin = strings.NewReader("y\n") // asked once
		f.ok(args...)
		if n := strings.Count(f.out.String(), "is not running?"); n != 1 {
			t.Errorf("%v asked %d times", args, n)
		}
		f.e.agreed = nil
	}
	f.e.Stdin = strings.NewReader("y\n")
	f.ok("continue", "work", "--from", "personal", "--yes")
	if len(*runs) != 3 {
		t.Errorf("%d runs", len(*runs))
	}
}

// The records of the target of a move count too, also when the session is not there yet.
func TestRecordOfTheTargetThatCannotBeRead(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "", noRun)
	badRecord(t, f, ".claude-personal")
	for _, args := range [][]string{{"move", "work:" + id, "personal", "--yes"}, {"resume", id, "personal", "--yes"}, {"continue", "personal", "--yes"}} {
		f.e.Stdin = strings.NewReader("n\n")
		f.refused(args, "~/.claude-personal/sessions/424242.json", "nothing was started or moved")
	}
	f.ok("resume", id) // nothing of the target is touched
	f.e.Stdin = strings.NewReader("y\n")
	f.ok("move", "work:"+id, "personal", "--yes")
	if len(*runs) != 1 {
		t.Errorf("%d runs", len(*runs))
	}
}

// A session that is seen to run, or may, is refused whatever else cannot be read.
func TestRecordThatCannotBeReadBesideARunningSession(t *testing.T) {
	for _, live := range []bool{true, false} {
		for _, dir := range []string{".claude-work", ".claude-personal"} {
			f, id, runs := spawnFixture(t, "org-a", "y\ny\ny\ny\n", noRun)
			badRecord(t, f, ".claude-work")
			why := "is running"
			if live {
				f.e.LibProcs = libTable{live: map[int]string{4242: "1"}}
				f.write(dir+"/sessions/4242.json", `{"pid":4242,"sessionId":"`+id+`","procStart":"1"}`)
			} else {
				why = "its process cannot be checked"
				f.write(dir+"/sessions/4242.json", `{"pid":4242,"sessionId":"`+id+`","pidDomain":"elsewhere"}`)
			}
			f.refused([]string{"move", "work:" + id, "personal", "--yes"}, why)
			if dir == ".claude-work" {
				f.refused([]string{"resume", id}, why)
			}
			if len(*runs) != 0 {
				t.Error("started")
			}
		}
	}
}

func TestSessionsThatCannotBeListed(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "y\n", noRun)
	dir := filepath.Join(f.home, ".claude-work", "sessions")
	must(t, os.MkdirAll(dir, 0o755))
	lock(t, dir, 0)
	for _, args := range [][]string{{"move", id, "personal", "--yes"}, {"resume", id, "personal", "--yes"}, {"continue", "personal", "--yes"}} {
		f.refused(args, "~/.claude-work/sessions cannot be listed", "make it readable")
		if f.out.Len() != 0 {
			t.Errorf("%v asked: %s", args, f.out)
		}
	}
	// the stand-in for claude cannot write its record there, as the one of spawnFixture does
	f.e.Spawn = func(s SpawnSpec, _ func(int)) (int, bool, error) {
		*runs = append(*runs, s)
		return 0, false, nil
	}
	f.ok("resume", id)
	contains(t, f.errb.String(), "cannot be read: ~/.claude-work/sessions")
	if len(*runs) != 1 {
		t.Errorf("%d runs", len(*runs))
	}
}

func TestContinueAsksAboutACopyThatCannotBeSeen(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-a", "n\n", noRun)
	f.account("third", "t@example.com")
	lock(t, filepath.Join(f.home, ".claude-third"), 0)
	f.refused([]string{"continue", "personal", "--yes"}, "newer copy of "+id, "~/.claude-third", "--from work says that this copy is meant")
	if len(*runs) != 0 {
		t.Fatal("started")
	}
	f.ok("continue", "personal", "--from", "work", "--yes")
}

// Nothing is asked or moved for a session whose directory is gone.
func TestResumeElsewhereNeedsTheDirectory(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-b", "y\n", noRun)
	must(t, os.Remove(f.e.Cwd))
	f.refused([]string{"resume", id, "personal"}, "belongs to "+f.e.Cwd, "ccma pickup "+id)
	if f.out.Len() != 0 || len(*runs) != 0 {
		t.Errorf("%s", f.out)
	}
	if _, err := os.Stat(f.home + "/.claude-personal/projects"); err == nil {
		t.Error("moved")
	}

	must(t, os.Mkdir(f.e.Cwd, 0o755))
	f.write(".claude-work/projects/"+slugOf(f.e.Cwd)+"/"+lostID+".jsonl", "{}\n")
	f.e.Cwd = f.home
	f.refused([]string{"resume", "work:" + lostID, "personal"}, "does not say which directory")
}

// The offer of `ccma run` at a limit moves the session too, and asks in the same way.
func TestOfferWithARecordThatCannotBeRead(t *testing.T) {
	var f *fixture
	f, _, runs := spawnFixture(t, "org-a", "y\ny\ny\n", func(n int, _ SpawnSpec) (int, bool) {
		if n == 1 {
			f.limit("work")
		}
		return 0, false
	})
	badRecord(t, f, ".claude-personal")
	f.ok("run", "work")
	contains(t, f.errb.String(), "~/.claude-personal/sessions/424242.json")
	if len(*runs) != 2 {
		t.Errorf("%d runs: %s", len(*runs), f.errb)
	}
}
