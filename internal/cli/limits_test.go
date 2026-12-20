package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

func limitedPayload(sid string, pct float64, resetsIn int64) string {
	b, _ := json.Marshal(map[string]any{
		"session_id": sid,
		"rate_limits": map[string]any{
			"five_hour": map[string]any{"used_percentage": pct, "resets_at": epoch.Unix() + resetsIn},
		},
	})
	return string(b)
}

func limitsFixture(t *testing.T) *fixture {
	f := useFixture(t)
	f.e.Vars["CLAUDE_CONFIG_DIR"] = f.home + "/.claude-personal"
	f.e.Vars["XDG_STATE_HOME"] = f.home + "/state"
	return f
}

func limitsOf(t *testing.T, f *fixture, name string) []ma.LimitInfo {
	r, err := ma.Limits(f.e.Inputs(), name)
	must(t, err)
	return r.Limits
}

func TestStatuslineRecordsLimitAndPassesThrough(t *testing.T) {
	f := limitsFixture(t)
	sid := "sess-1"
	payload := limitedPayload(sid, 100, 3600)
	f.e.Stdin = strings.NewReader(payload)
	f.runOut = "my status line\n"
	if code := f.run("limits", "statusline", "--", "mystatus", "--flag"); code != 0 {
		t.Fatalf("code %d", code)
	}
	if f.out.String() != "my status line\n" {
		t.Fatalf("stdout %q", f.out)
	}
	if len(f.ran) != 1 || f.ran[0].Path != "mystatus" || strings.Join(f.ran[0].Args, " ") != "--flag" {
		t.Fatalf("ran %+v", f.ran)
	}
	got, err := os.ReadFile(filepath.Join(f.home, "state/claude-code-multi-account/statusline", sid+".json"))
	must(t, err)
	if string(got) != payload {
		t.Fatalf("stored %q", got)
	}
	ls := limitsOf(t, f, "personal")
	if len(ls) != 1 || ls[0].Window != "five_hour" || ls[0].Until != "2026-12-21T13:00:00Z" || *ls[0].UpdatedBy != "ccma" {
		t.Fatalf("limits %+v", ls)
	}
	if len(limitsOf(t, f, "work")) != 0 {
		t.Fatal("wrong account marked")
	}
	if fi, _ := os.Stat(filepath.Join(f.home, "state/claude-code-multi-account/statusline")); fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", fi.Mode())
	}
}

func TestStatuslineBelowLimitRecordsNothing(t *testing.T) {
	f := limitsFixture(t)
	f.e.Stdin = strings.NewReader(limitedPayload("s", 40, 3600))
	f.run("limits", "statusline")
	if len(limitsOf(t, f, "personal")) != 0 {
		t.Fatal("recorded")
	}
	if f.out.Len() != 0 {
		t.Fatal("no wrapped command, no output")
	}
}

func TestStatuslineNeverFails(t *testing.T) {
	f := limitsFixture(t)
	// garbage stdin still runs the wrapped command
	f.e.Stdin = strings.NewReader("not json")
	f.runOut = "ok"
	if code := f.run("limits", "statusline", "--", "x"); code != 0 || f.out.String() != "ok" {
		t.Fatalf("%d %q", code, f.out)
	}
	// unresolvable account and failing command: exit 0, errors on stderr
	f2 := limitsFixture(t)
	f2.e.Vars["CLAUDE_CONFIG_DIR"] = f2.home + "/.claude-missing"
	f2.e.Stdin = strings.NewReader(limitedPayload("s", 100, 60))
	f2.e.Run = func(RunSpec) error { return os.ErrNotExist }
	if code := f2.run("limits", "statusline", "--", "x"); code != 0 {
		t.Fatalf("code %d", code)
	}
	if f2.errb.Len() == 0 {
		t.Fatal("expected a note on stderr")
	}
	// path traversal in the session id must not write outside the state dir
	f3 := limitsFixture(t)
	f3.e.Stdin = strings.NewReader(limitedPayload("../../evil", 10, 60))
	f3.run("limits", "statusline")
	if _, err := os.Stat(filepath.Join(f3.home, "evil.json")); err == nil {
		t.Fatal("wrote outside the state dir")
	}
}

func TestStatuslineDefaultResolvesToSlotAccount(t *testing.T) {
	f := useFixture(t)
	f.e.Vars["XDG_STATE_HOME"] = f.home + "/state"
	f.e.Stdin = strings.NewReader(limitedPayload("s2", 100, 60))
	f.run("limits", "statusline")
	if len(limitsOf(t, f, "work")) != 1 {
		t.Fatal("expected the slot account to be marked")
	}
}

func TestHookUsesStoredPayload(t *testing.T) {
	f := limitsFixture(t)
	sid := "sess-2"
	f.e.Stdin = strings.NewReader(limitedPayload(sid, 100, 7200))
	f.run("limits", "statusline")
	// clear the mark the statusline made, so only the hook can set it
	_, err := ma.ClearLimited(f.e.Inputs(), "personal", "five_hour", nil)
	must(t, err)
	f.e.Stdin = strings.NewReader(`{"session_id":"` + sid + `","error":"rate_limit"}`)
	if code := f.run("limits", "hook"); code != 0 {
		t.Fatal(code)
	}
	ls := limitsOf(t, f, "personal")
	if len(ls) != 1 || ls[0].Until != "2026-12-21T14:00:00Z" {
		t.Fatalf("%+v", ls)
	}
	// other errors and unknown sessions record nothing
	_, _ = ma.ClearLimited(f.e.Inputs(), "personal", "five_hour", nil)
	f.e.Stdin = strings.NewReader(`{"session_id":"` + sid + `","error":"server_error"}`)
	f.run("limits", "hook")
	f.e.Stdin = strings.NewReader(`{"session_id":"unknown","error":"rate_limit"}`)
	f.run("limits", "hook")
	f.e.Stdin = strings.NewReader(`garbage`)
	if code := f.run("limits", "hook"); code != 0 {
		t.Fatal(code)
	}
	if len(limitsOf(t, f, "personal")) != 0 {
		t.Fatal("recorded unexpectedly")
	}
}

func TestLimitsUsage(t *testing.T) {
	f := newFixture(t)
	if f.run("limits") != 2 || f.run("limits", "nope") != 2 {
		t.Fatal("usage exit code")
	}
}
