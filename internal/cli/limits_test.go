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
	f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, ".claude-personal")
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
	ls := limitsOf(t, f, "personal")
	if len(ls) != 1 || ls[0].Window != "five_hour" || ls[0].Until != "2026-12-21T13:00:00Z" || *ls[0].UpdatedBy != "claude-code-multi-account" {
		t.Fatalf("limits %+v", ls)
	}
	if len(limitsOf(t, f, "work")) != 0 {
		t.Fatal("wrong account marked")
	}
	must(t, filepath.WalkDir(ma.OSDirs(f.e.Inputs()).State, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if b, _ := os.ReadFile(p); strings.Contains(p+string(b), sid) {
			t.Errorf("%s holds the payload", p)
		}
		return nil
	}))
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

func TestHookUsesCachedUsage(t *testing.T) {
	f := limitsFixture(t)
	f.write(".claude-personal/.claude.json", `{"oauthAccount":{"accountUuid":"u","organizationUuid":"o"},"cachedUsageUtilization":{"accountUuid":"u","fetchedAtMs":`+
		itoa(int(epoch.UnixMilli()))+`,"utilization":{"five_hour":{"utilization":100,"resets_at":"2026-12-21T14:00:00Z"}}}}`)
	// other errors and input that is not understood record nothing
	for _, in := range []string{`{"error":"server_error"}`, `garbage`, `null`} {
		f.e.Stdin = strings.NewReader(in)
		if code := f.run("limits", "hook"); code != 0 {
			t.Fatal(code)
		}
	}
	if len(limitsOf(t, f, "personal")) != 0 {
		t.Fatal("recorded unexpectedly")
	}
	f.e.Stdin = strings.NewReader(`{"error":"rate_limit"}`)
	if code := f.run("limits", "hook"); code != 0 {
		t.Fatal(code)
	}
	ls := limitsOf(t, f, "personal")
	if len(ls) != 1 || ls[0].Until != "2026-12-21T14:00:00Z" {
		t.Fatalf("%+v %s", ls, f.errb.String())
	}
}

func TestLimitsUsage(t *testing.T) {
	f := newFixture(t)
	if f.run("limits") != 2 || f.run("limits", "nope") != 2 {
		t.Fatal("usage exit code")
	}
}
