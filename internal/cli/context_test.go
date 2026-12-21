package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hookContext runs the hook and returns the text it adds, empty when it adds none.
func hookContext(t *testing.T, f *fixture, event, transcript string) string {
	t.Helper()
	in, _ := json.Marshal(map[string]string{"hook_event_name": event, "transcript_path": transcript})
	f.e.Stdin = strings.NewReader(string(in))
	if code := f.run("context", "hook"); code != 0 {
		t.Fatalf("code %d", code)
	}
	if f.out.Len() == 0 {
		return ""
	}
	var out struct {
		HookSpecificOutput struct{ HookEventName, AdditionalContext string }
	}
	must(t, json.Unmarshal(f.out.Bytes(), &out))
	if out.HookSpecificOutput.HookEventName != event {
		t.Fatalf("event %q", out.HookSpecificOutput.HookEventName)
	}
	return out.HookSpecificOutput.AdditionalContext
}

func TestContextNamesTheAccounts(t *testing.T) {
	f := useFixture(t)
	f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, ".claude-personal")
	for _, event := range []string{"SessionStart", "SubagentStart"} {
		s := hookContext(t, f, event, f.home+"/.claude-personal/projects/-x/id.jsonl")
		contains(t, s, `runs on the account "personal"`, "are in ~/.claude-personal.", "Other accounts: work (~/.claude-work).")
		for _, no := range []string{"@example.com", "Org ", "uuid-", "skill", "default"} {
			if strings.Contains(s, no) {
				t.Errorf("holds %q:\n%s", no, s)
			}
		}
	}
	if s := hookContext(t, f, "PreToolUse", ""); s != "" {
		t.Errorf("another event: %s", s)
	}
}

func TestContextThroughTheSlot(t *testing.T) {
	f := useFixture(t)
	f.write("proj/x", "")
	f.run("claim", "personal", f.home+"/proj") // where to start, not what runs
	contains(t, hookContext(t, f, "SessionStart", ""), `account "work", through ~/.claude,`, "Other accounts: personal")
}

func TestContextSilent(t *testing.T) {
	// one account, reached through the slot
	f := newFixture(t)
	f.account("work", "w@example.com")
	f.managed("work")
	if s := hookContext(t, f, "SessionStart", ""); s != "" {
		t.Errorf("one account: %s", s)
	}
	// one account and no ~/.claude at all
	f = newFixture(t)
	f.e.Vars["CLAUDE_CONFIG_DIR"] = f.account("work", "w@example.com")
	if s := hookContext(t, f, "SessionStart", ""); s != "" {
		t.Errorf("default does not exist: %s", s)
	}
	// it cannot be told which account this is
	f = useFixture(t)
	f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, ".claude-work")
	if s := hookContext(t, f, "SessionStart", f.home+"/.claude-personal/projects/-x/id.jsonl"); s != "" {
		t.Errorf("disagreement: %s", s)
	}
	f.e.Stdin = strings.NewReader("garbage")
	if code := f.run("context", "hook"); code != 0 || f.out.Len() != 0 {
		t.Errorf("garbage: %d %s", code, f.out)
	}
}

func TestContextForeignDirectory(t *testing.T) {
	f := useFixture(t)
	f.write("other/x", "")
	f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, "other")
	contains(t, hookContext(t, f, "SessionStart", ""), "runs in ~/other, which is not one of the named accounts", "personal (", "work (")
}

func TestContextPointsToTheSkillOnlyWhenInstalled(t *testing.T) {
	f := useFixture(t)
	f.e.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, ".claude-personal")
	f.e.Vars["CLAUDE_PLUGIN_ROOT"] = f.home + "/plugin" // a plugin without the skill
	f.write(".claude-work/skills/claude-code-accounts/SKILL.md", "x")
	if s := hookContext(t, f, "SessionStart", ""); strings.Contains(s, "skill") {
		t.Errorf("the skill of another account: %s", s)
	}
	f.write(".claude-personal/skills/claude-code-accounts/SKILL.md", "x")
	contains(t, hookContext(t, f, "SessionStart", ""), "skill `claude-code-accounts`")
	f.write("plugin/skills/claude-code-accounts/SKILL.md", "x")
	contains(t, hookContext(t, f, "SessionStart", ""), "skill `multi-account-for-claude-code:claude-code-accounts`")
}

func TestContextByHand(t *testing.T) {
	f := useFixture(t)
	if code := f.run("context"); code != 0 {
		t.Fatal(f.errb.String())
	}
	contains(t, f.out.String(), "This machine has several Claude Code accounts")
	if f.run("context", "nope") != 2 {
		t.Fatal("usage exit code")
	}
}

// The names the binary looks for are those of the plugin in this repository.
func TestPluginNames(t *testing.T) {
	b, err := os.ReadFile("../../plugin/.claude-plugin/plugin.json")
	must(t, err)
	var m struct{ Name string }
	must(t, json.Unmarshal(b, &m))
	if m.Name != pluginName {
		t.Errorf("plugin name %q", m.Name)
	}
	s, err := os.ReadFile("../../plugin/skills/" + skillName + "/SKILL.md")
	must(t, err)
	contains(t, string(s), "name: "+skillName+"\n")
}
