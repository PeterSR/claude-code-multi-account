package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

func (f *fixture) limitModel(name, model string) {
	f.t.Helper()
	_, err := ma.MarkLimited(f.e.Inputs(), name, ma.LimitEntry{Window: "seven_day", Model: &model, Until: f.clock.t.Add(48 * time.Hour), UpdatedBy: "t"})
	must(f.t, err)
}

// cachedMeters is a global config whose usage cache has the week of all models at 40 percent and
// the week of fable at pct.
func cachedMeters(account, org, pct string) string {
	return `{"oauthAccount":{"accountUuid":"` + account + `","organizationUuid":"` + org + `"},"cachedUsageUtilization":{"accountUuid":"` + account +
		`","fetchedAtMs":` + itoa(int(epoch.UnixMilli())) + `,"utilization":{"seven_day":{"utilization":40,"resets_at":"2026-12-24T12:00:00Z"},"limits":[` +
		`{"kind":"weekly_all","percent":40,"resets_at":"2026-12-24T12:00:00Z","scope":null},` +
		`{"kind":"weekly_scoped","percent":100,"percent_precise":` + pct + `,"resets_at":"2026-12-24T12:00:00Z","scope":{"model":{"id":null,"display_name":"Fable"},"surface":null},"scope_key":"fable"}]}}}`
}

func TestKeyCovers(t *testing.T) {
	for _, c := range []struct {
		key, model string
		want       bool
	}{
		{"fable", "claude-fable-5-2", true},
		{"fable", "fable[1m]", true},
		{"fable", "Fable", true},
		{"fable", "opus", false},
		{"opus", "opusplan", false},
		{"fable", "", false},
		{"claude-fable-5-2", "claude-fable-5-2", true},
	} {
		if got := keyCovers(c.key, c.model); got != c.want {
			t.Errorf("%s covers %q: %v", c.key, c.model, got)
		}
	}
}

func TestModelLimitDecidesOnlyForThatModel(t *testing.T) {
	f := bindFixture(t)
	f.write("proj/.claude-code-multi-account", "work, personal\n")
	f.limitModel("work", "fable")
	runs := func(want string, args ...string) {
		t.Helper()
		if f.run(append([]string{"exec", "--"}, args...)...); f.ranAs() != want {
			t.Errorf("%v: ran as %s, want %s", args, f.ranAs(), want)
		}
	}
	runs("work")
	runs("work", "--model", "opus")
	runs("personal", "--model", "claude-fable-5-2")
	runs("personal", "--model=fable")
	runs("work", "--", "--model=fable") // a prompt, not a flag
	f.write(".claude-work/settings.json", `{"model":"fable[1m]"}`)
	runs("personal")
	runs("work", "--model", "opus")
	f.run("which")
	contains(t, f.out.String(), "personal (", "work: limited until")
	f.e.Vars["ANTHROPIC_MODEL"] = "opus"
	runs("work")
}

// answered adds an answer of a model to the session's transcript, then a note of Claude Code itself.
func (f *fixture) answered(account, id, model string) {
	f.write(".claude-"+account+"/projects/"+slugOf(f.e.Cwd)+"/"+id+".jsonl",
		`{"type":"session-owner","accountUuid":"uuid-w","organizationUuid":"org-a","sessionId":"`+id+`"}`+"\n"+
			`{"type":"assistant","cwd":"`+f.e.Cwd+`","message":{"model":"claude-opus-5-5"}}`+"\n"+
			`{"type":"assistant","cwd":"`+f.e.Cwd+`","message":{"model":"`+model+`"}}`+"\n"+
			`{"type":"assistant","isSidechain":true,"message":{"model":"claude-haiku-5-5"}}`+"\n"+
			`{"type":"assistant","message":{"model":"<synthetic>"}}`+"\n")
}

// The model comes from the session, since /model may have changed it after the start.
func TestRunContinuesWhenTheModelOfTheSessionRunsOut(t *testing.T) {
	for _, c := range []struct {
		model, pct string
		runs       int
	}{
		{"claude-fable-5-2", "100", 2},
		{"claude-fable-5-2", "99.1", 1}, // shown as 100 by Claude Code, but it still works
		{"claude-opus-5-5", "100", 1},
	} {
		t.Run(c.model+" "+c.pct, func(t *testing.T) {
			var f *fixture
			var id string
			f, id, runs := spawnFixture(t, "org-a", "y\n", func(n int, s SpawnSpec) (int, bool) {
				if n == 1 {
					f.answered("work", id, c.model)
					f.write(".claude-work/.claude.json", cachedMeters("uuid-w", "org-a", c.pct))
				}
				return 0, false
			})
			f.run("run", "work", "--", "--model", "opus")
			if len(*runs) != c.runs {
				t.Fatalf("%d runs: %s%s", len(*runs), f.out, f.errb)
			}
		})
	}
}

func TestRunOffersNothingWhenAnotherCredentialIsBilled(t *testing.T) {
	var f *fixture
	f, _, runs := spawnFixture(t, "org-a", "y\n", func(int, SpawnSpec) (int, bool) {
		f.write(".claude-work/.claude.json", cachedMeters("uuid-w", "org-a", "100"))
		f.limit("work")
		return 0, false
	})
	f.e.Vars["ANTHROPIC_API_KEY"] = "x"
	if f.run("run", "work"); len(*runs) != 1 {
		t.Fatalf("%d runs", len(*runs))
	}
}

func TestStatuslineIgnoresLimitsOfAnotherCredential(t *testing.T) {
	f := limitsFixture(t)
	f.e.Vars["ANTHROPIC_API_KEY"] = "x"
	f.e.Stdin = strings.NewReader(limitedPayload("s", 100, 3600))
	if code := f.run("limits", "statusline"); code != 0 || len(limitsOf(t, f, "personal")) != 0 {
		t.Fatalf("code %d: %+v", code, limitsOf(t, f, "personal"))
	}
}

// A second directory with the same login is just as limited.
func TestLimitCountsForEveryDirectoryOfTheLogin(t *testing.T) {
	f := limitsFixture(t)
	f.write(".claude-twin/.claude.json", `{"oauthAccount":{"accountUuid":"uuid-personal","organizationUuid":"org-personal"}}`)
	f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, ".claude-twin")
	f.e.Stdin = strings.NewReader(limitedPayload("s", 100, 3600))
	f.run("limits", "statusline")
	if f.e.limitedUntil("personal", "").IsZero() || !f.e.limitedUntil("work", "").IsZero() {
		t.Fatalf("personal %+v, work %+v: %s", limitsOf(t, f, "personal"), limitsOf(t, f, "work"), f.errb)
	}
}

func TestHookRecordsTheLimitOfOneModel(t *testing.T) {
	f := limitsFixture(t)
	f.write(".claude-personal/.claude.json", cachedMeters("uuid-personal", "org-personal", "100"))
	f.e.Stdin = strings.NewReader(`{"error":"rate_limit"}`)
	f.run("limits", "hook")
	ls := limitsOf(t, f, "personal")
	if len(ls) != 1 || str(ls[0].Model, "") != "fable" || !f.e.limitedUntil("personal", "opus").IsZero() || f.e.limitedUntil("personal", "claude-fable-5-2").IsZero() {
		t.Fatalf("%+v: %s", ls, f.errb)
	}
	f.run("status")
	contains(t, f.out.String(), "available  fable limited until 2026-12-24T12:00:00Z  7d 40%  fable 100%")
	f.run("status", "--json")
	var doc statusDoc
	must(t, json.Unmarshal(f.out.Bytes(), &doc))
	for _, a := range doc.Accounts {
		if a.Name == "personal" && (len(a.Limits) != 1 || len(a.UsageLimits) != 2 || !a.Available) {
			t.Errorf("%+v", a)
		}
	}
	f.run("limits", "clear", "personal", "--window", "seven_day", "--model", "fable")
	if len(limitsOf(t, f, "personal")) != 0 {
		t.Error("not cleared")
	}
}
