package cli

import (
	"strings"
	"testing"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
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
		d, err := ma.Detect(f.e.Inputs(), ma.DetectOptions{})
		must(t, err)
		a, err := f.e.sessionAccount(d, c.transcript)
		got := ""
		if err == nil {
			got = a.Name
		}
		if got != c.want {
			t.Errorf("%+v: got %q (%v)", c, got, err)
		}
	}
}

func TestSessionByIDOrReference(t *testing.T) {
	f := useFixture(t) // work is active, so default is a link to it
	const only, both, here = "aaaaaaaa-1", "bbbbbbbb-2", "cccccccc-3"
	put := func(account, id string) {
		f.write(".claude-"+account+"/projects/-x/"+id+".jsonl", `{"type":"session-owner","organizationUuid":"org-personal"}`+"\n")
	}
	f.account("third", "t@example.com")
	put("work", only)
	put("work", both)
	put("third", both)
	put("personal", here)

	for _, s := range []string{only, "work:" + only, "default:" + only} {
		if f.run("find", s) != 0 {
			t.Errorf("find %s: %s", s, f.errb)
		}
		contains(t, f.out.String(), "work:"+only+"  ")
	}
	f.run("find", "third:"+both)
	contains(t, f.out.String(), "third:"+both)
	if strings.Contains(f.out.String(), "work:") {
		t.Errorf("another account: %s", f.out)
	}
	for s, want := range map[string]string{
		"personal:" + only: "not found in personal",
		"nope:" + only:     "ACCOUNT_NOT_FOUND",
		"work:a/b":         "INVALID_SESSION_REF",
	} {
		if f.run("find", s) != 1 {
			t.Errorf("find %s succeeded", s)
		}
		contains(t, f.errb.String(), want)
	}

	for s, want := range map[string]string{
		both:   "say which one to move",
		here:   "already in personal",
		"none": "not found in any account",
	} {
		if f.run("move", s, "personal", "--yes") != 1 {
			t.Errorf("move %s succeeded", s)
		}
		contains(t, f.errb.String(), want)
	}
	if f.run("move", only, "personal", "--yes") != 0 {
		t.Fatalf("%s%s", f.out, f.errb)
	}
	contains(t, f.out.String(), "moved work:"+only+" to personal")
}
