package cli

import (
	"encoding/json"
	"path/filepath"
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

// The library finds the account of a hook. What is ours is to ask it, and to say and record nothing when it cannot tell.
func TestAccountOfTheSessionOfAHook(t *testing.T) {
	for _, c := range []struct {
		name, env, transcript, want string
		vars                        map[string]string
	}{
		{"plain claude", "", ".claude", "work", nil},
		{"pinned", ".claude-personal", ".claude-personal", "personal", nil},
		{"no transcript", ".claude-personal", "", "personal", nil},
		{"they disagree", ".claude-work", ".claude-personal", "", nil},
		{"a key", ".claude-personal", ".claude-personal", "", map[string]string{"ANTHROPIC_API_KEY": "x"}},
		{"the login of another directory", ".claude-personal", ".claude-personal", "", map[string]string{"CLAUDE_SECURESTORAGE_CONFIG_DIR": "/elsewhere"}},
		{"the variable was removed, and maybe a key", "", ".claude-personal", "", nil},
		{"Claude Code hides the environment", "", ".claude", "", map[string]string{"CLAUDE_CODE_SUBPROCESS_ENV_SCRUB": "1"}},
	} {
		f := useFixture(t)
		f.e.Vars["XDG_STATE_HOME"] = f.home + "/state"
		for k, v := range c.vars {
			f.e.Vars[k] = v
		}
		if c.env != "" {
			f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, c.env)
		}
		var payload map[string]any
		must(t, json.Unmarshal([]byte(limitedPayload("s", 100, 60)), &payload))
		if c.transcript != "" {
			payload["transcript_path"] = filepath.Join(f.home, c.transcript, "projects", "-x", "s.jsonl")
		}
		in, _ := json.Marshal(payload)
		f.e.Stdin = strings.NewReader(string(in))
		f.ok("limits", "statusline")
		for _, name := range []string{"work", "personal"} {
			if got := len(limitsOf(t, f, name)) == 1; got != (name == c.want) {
				t.Errorf("%s: recorded for %s: %v (%s)", c.name, name, got, f.errb)
			}
		}
	}

	// the text about the accounts needs no login, so it can say more
	f := useFixture(t)
	contains(t, hookContext(t, f, "SessionStart", f.home+"/.claude-personal/projects/-x/id.jsonl"), `account "personal"`)
	if s := hookContext(t, f, "SessionStart", f.home+"/elsewhere/id.jsonl"); s != "" {
		t.Errorf("a transcript of no account: %s", s)
	}
	contains(t, f.errb.String(), "cannot tell which account", "unknown_path")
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
