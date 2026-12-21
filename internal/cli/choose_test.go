package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// bindFixture has two accounts, work active, a real claude on PATH and ~/proj as directory.
func bindFixture(t *testing.T) *fixture {
	f := useFixture(t)
	realClaude(t, f)
	must(t, os.MkdirAll(f.e.Cwd, 0o755))
	f.e.Vars["CLAUDE_CODE_MULTI_ACCOUNT_CLI_TRUST_REPO_MARKERS"] = "1" // the temp directory may be below a .git
	return f
}

func (f *fixture) limit(name string) {
	f.t.Helper()
	_, err := ma.MarkLimited(f.e.Inputs(), name, ma.LimitEntry{Window: "five_hour", Until: f.clock.t.Add(time.Hour), UpdatedBy: "t"})
	must(f.t, err)
}

func (f *fixture) ranAs() string {
	f.t.Helper()
	if len(f.execd) == 0 {
		f.t.Fatalf("nothing ran: %s", f.errb.String())
	}
	m := envMap(f.execd[len(f.execd)-1].env)
	return m["CLAUDE_CODE_MULTI_ACCOUNT"]
}

func TestClaimDecidesExecRunAndWhich(t *testing.T) {
	f := bindFixture(t)
	if f.run("exec"); f.ranAs() != "work" {
		t.Fatalf("unbound: %s", f.ranAs())
	}
	if code := f.run("claim", "personal"); code != 0 {
		t.Fatal(f.errb.String())
	}
	for _, cmd := range []string{"exec", "run"} {
		if f.run(cmd); f.ranAs() != "personal" {
			t.Fatalf("%s: %s", cmd, f.ranAs())
		}
		contains(t, f.errb.String(), "running claude as personal", "claims "+f.e.Cwd)
	}
	f.run("which")
	contains(t, f.out.String(), "personal (claims "+f.e.Cwd+")", "available")
	f.run("unclaim", "personal")
	if f.run("exec"); f.ranAs() != "work" {
		t.Fatalf("after unclaim: %s", f.ranAs())
	}
}

func TestClaimOfMissingAccountIsNotGuessed(t *testing.T) {
	f := bindFixture(t)
	f.write("proj/.claude-code-multi-account", "gone\n")
	if code := f.run("exec"); code != 1 || len(f.execd) != 0 {
		t.Fatalf("code %d, ran %v", code, f.execd)
	}
	contains(t, f.errb.String(), "ACCOUNT_NOT_FOUND")
}

func TestListSkipsLimitedAndNeverRefuses(t *testing.T) {
	f := bindFixture(t)
	f.write("proj/.claude-code-multi-account", "work, personal\n")
	f.limit("work")
	if f.run("exec"); f.ranAs() != "personal" {
		t.Fatalf("limited first: %s", f.ranAs())
	}
	contains(t, f.errb.String(), "work is limited until")
	f.limit("personal")
	if f.run("exec"); f.ranAs() != "work" {
		t.Fatalf("all limited: %s", f.ranAs())
	}
	contains(t, f.errb.String(), "every account listed for this directory is limited")
}

func TestLimitsSetAndClear(t *testing.T) {
	f := bindFixture(t)
	if code := f.run("limits", "set", "work", "--until", "2d"); code != 0 {
		t.Fatal(f.errb.String())
	}
	if f.e.limitedUntil("work", "") != epoch.AddDate(0, 0, 2) {
		t.Fatal(f.e.limitedUntil("work", ""))
	}
	for _, bad := range []string{"soon", "-5h", "2020-01-01T00:00:00Z"} {
		if code := f.run("limits", "set", "work", "--until="+bad); code != 2 {
			t.Fatalf("%s: code %d", bad, code)
		}
	}
	f.run("limits", "clear", "work")
	contains(t, f.out.String(), "cleared 1 limit(s) of work")
	if !f.e.limitedUntil("work", "").IsZero() {
		t.Fatal("still limited")
	}
}

// spawnFixture is moveFixture in a terminal with a claude that ends as onRun says.
func spawnFixture(t *testing.T, org, answers string, onRun func(n int, s SpawnSpec) (int, bool)) (*fixture, string, *[]SpawnSpec) {
	f, id := moveFixture(t, org)
	realClaude(t, f)
	must(t, os.MkdirAll(f.e.Cwd, 0o755))
	f.e.Terminal, f.e.Interactive = true, true
	f.e.Stdin = strings.NewReader(answers)
	var runs []SpawnSpec
	f.e.Spawn = func(s SpawnSpec, started func(int)) (int, bool, error) {
		runs = append(runs, s)
		f.write(filepath.Base(envMap(s.Env)["CLAUDE_CONFIG_DIR"])+"/sessions/777.json", `{"pid":777,"sessionId":"`+id+`"}`)
		started(777)
		code, sig := onRun(len(runs), s)
		return code, sig, nil
	}
	return f, id, &runs
}

func TestRunContinuesOnNextAccount(t *testing.T) {
	var f *fixture
	f, id, runs := spawnFixture(t, "org-a", "y\n", func(n int, s SpawnSpec) (int, bool) {
		if n == 1 {
			f.limit("work")
			return 0, false
		}
		return 7, false
	})
	if code := f.run("run", "work"); code != 7 || len(*runs) != 2 {
		t.Fatalf("code %d, runs %d: %s", code, len(*runs), f.errb.String())
	}
	second := (*runs)[1]
	if envMap(second.Env)["CLAUDE_CODE_MULTI_ACCOUNT"] != "personal" || !same(second.Dir, f.e.Cwd) {
		t.Fatalf("%+v", second)
	}
	if got := second.Argv; len(got) != 4 || got[1] != "--resume" || got[2] != id || got[3] != "--allow-account-switch" {
		t.Fatalf("argv %v", got)
	}
}

func TestRunDoesNotContinue(t *testing.T) {
	limitWork := func(f **fixture, sig bool) func(int, SpawnSpec) (int, bool) {
		return func(int, SpawnSpec) (int, bool) { (*f).limit("work"); return 3, sig }
	}
	for name, c := range map[string]struct {
		org, answer string
		sig, before bool
	}{
		"answer no":                {"org-a", "n\n", false, false},
		"no answer":                {"org-a", "", false, false},
		"other organization no":    {"org-b", "n\n", false, false},
		"stopped by a signal":      {"org-a", "y\n", true, false},
		"limited before the start": {"org-a", "y\n", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			var f *fixture
			f, _, runs := spawnFixture(t, c.org, c.answer, nil)
			run := limitWork(&f, c.sig)
			f.e.Spawn = func(s SpawnSpec, started func(int)) (int, bool, error) {
				*runs = append(*runs, s)
				started(777)
				code, sig := run(0, s)
				return code, sig, nil
			}
			if c.before {
				f.limit("work")
			}
			if code := f.run("run", "work"); code != 3 || len(*runs) != 1 {
				t.Fatalf("code %d, runs %d", code, len(*runs))
			}
			if _, err := os.Stat(filepath.Join(f.home, ".claude-personal/projects")); err == nil {
				t.Fatal("the session was copied")
			}
		})
	}
}

func TestRunRecordsLimitFromCachedUsage(t *testing.T) {
	var f *fixture
	f, _, runs := spawnFixture(t, "org-a", "y\n", func(n int, s SpawnSpec) (int, bool) {
		if n == 1 {
			f.write(".claude-work/.claude.json", `{"oauthAccount":{"accountUuid":"uuid-work"},"cachedUsageUtilization":{"accountUuid":"uuid-work","fetchedAtMs":`+
				itoa(int(epoch.UnixMilli()))+`,"utilization":{"five_hour":{"utilization":100,"resets_at":"2026-12-21T14:00:00Z"}}}}`)
		}
		return 0, false
	})
	f.run("run", "work")
	if len(*runs) != 2 || f.e.limitedUntil("work", "") != epoch.Add(2*time.Hour) {
		t.Fatalf("runs %d, until %v: %s", len(*runs), f.e.limitedUntil("work", ""), f.errb.String())
	}
}

func TestContinueCommand(t *testing.T) {
	f, id, runs := spawnFixture(t, "org-b", "", func(int, SpawnSpec) (int, bool) { return 0, false })
	if code := f.run("continue", "--yes"); code != 1 || len(*runs) != 0 {
		t.Fatalf("another organization needs its own yes: code %d", code)
	}
	if code := f.run("continue", "--allow-org-change", "--", "--model", "opus"); code != 0 || len(*runs) != 1 {
		t.Fatalf("code %d: %s", code, f.errb.String())
	}
	got := (*runs)[0]
	if envMap(got.Env)["CLAUDE_CODE_MULTI_ACCOUNT"] != "personal" || got.Argv[2] != id || got.Argv[len(got.Argv)-1] != "opus" {
		t.Fatalf("%v", got.Argv)
	}
	f.e.Terminal = false
	if code := f.run("continue"); code != 1 {
		t.Fatal("needs a terminal")
	}
}

func TestMarkerInRepositoryIsIgnored(t *testing.T) {
	f := bindFixture(t)
	delete(f.e.Vars, "CLAUDE_CODE_MULTI_ACCOUNT_CLI_TRUST_REPO_MARKERS")
	must(t, os.MkdirAll(filepath.Join(f.e.Cwd, ".git"), 0o755))
	f.write("proj/.claude-code-multi-account", "personal\n")
	if f.run("exec"); f.ranAs() != "work" {
		t.Fatalf("ran as %s", f.ranAs())
	}
	f.run("which")
	contains(t, f.out.String(), "inside a git working tree")
}
