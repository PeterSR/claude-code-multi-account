package cli

import (
	"strings"
	"testing"
)

// claude obeys only CLAUDE_CONFIG_DIR, so a claim on the directory does not say what a running
// session uses.
func TestStatuslineIgnoresTheClaimOfTheDirectory(t *testing.T) {
	f := useFixture(t)
	f.e.Vars["XDG_STATE_HOME"] = f.home + "/state"
	f.write("proj/x", "")
	if f.run("claim", "personal", f.home+"/proj") != 0 {
		t.Fatal(f.errb.String())
	}
	f.e.Stdin = strings.NewReader(limitedPayload("s", 100, 60))
	f.run("limits", "statusline")
	if len(limitsOf(t, f, "personal")) != 0 || len(limitsOf(t, f, "work")) != 1 {
		t.Fatalf("personal %v, work %v", limitsOf(t, f, "personal"), limitsOf(t, f, "work"))
	}
}

func TestSessionAccountFromTheTranscript(t *testing.T) {
	f := useFixture(t)
	personal := f.home + "/.claude-personal/projects/-x/id.jsonl"
	for _, c := range []struct{ env, transcript, want string }{
		{"", "", "work"},
		{"", f.home + "/.claude/projects/-x/id.jsonl", "work"},
		{"", personal, "personal"}, // the variable was removed from the environment
		{"", f.home + "/.claude-personal/projects/-x/id/subagents/a.jsonl", "personal"},
		{f.home + "/.claude-personal", personal, "personal"},
		{f.home + "/.claude-personal", "", "personal"},
		{f.home + "/.claude-personal", "/tmp/elsewhere.jsonl", "personal"},
		{f.home + "/.claude-work", personal, ""},
	} {
		f.e.Vars["CLAUDE_CONFIG_DIR"] = c.env
		res, err := f.e.sessionResolution(c.transcript)
		got := ""
		if err == nil {
			got = str(res.AliasOf, str(res.Account, ""))
		}
		if got != c.want {
			t.Errorf("%+v: got %q (%v)", c, got, err)
		}
	}
}
