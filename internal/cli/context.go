package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// skillName is the skill of the plugin in this repository, and its folder.
const skillName = "claude-code-accounts"

// pluginName cannot be the name of the project: Claude Code reserves names that start with "claude-".
const pluginName = "multi-account-for-claude-code"

// cmdContext prints what Claude should know about the accounts of this machine. `context hook` is
// the SessionStart and SubagentStart hook that puts it in Claude's context.
func cmdContext(e *Env, args []string) int {
	switch {
	case len(args) == 0:
		current, _ := e.hookAccount(map[string]any{}, ma.DetectOptions{NoLogins: true})
		text, err := e.contextText(current)
		if err != nil {
			return e.fail(err)
		}
		if text != "" {
			e.printf("%s", text)
		}
		return 0
	case len(args) == 1 && args[0] == "hook":
		return contextHook(e)
	}
	e.errorf("usage: ccma context [hook]")
	return 2
}

// contextHook always returns 0: a session must start whatever goes wrong here.
func contextHook(e *Env) (code int) {
	defer func() {
		if r := recover(); r != nil {
			e.errorf("ccma: internal error: %v", r)
			code = 0
		}
	}()
	stdin, err := io.ReadAll(e.Stdin)
	if err != nil {
		e.errorf("ccma: cannot read stdin: %v", err)
		return 0
	}
	var input map[string]any
	if json.Unmarshal(stdin, &input) != nil {
		e.errorf("ccma: hook input is not a JSON object")
		return 0
	}
	event, _ := input["hook_event_name"].(string)
	if event != "SessionStart" && event != "SubagentStart" {
		return 0
	}
	current, err := e.hookAccount(input, ma.DetectOptions{NoLogins: true})
	if err != nil {
		e.errorf("ccma: %v", err)
		return 0
	}
	text, err := e.contextText(current)
	if err != nil {
		e.errorf("ccma: %v", err)
		return 0
	}
	if text == "" {
		return 0
	}
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": event, "additionalContext": text,
	}})
	e.printf("%s", b)
	return 0
}

// contextText is empty when there is only one account, since there is nothing to get wrong then. It
// holds names and paths only: who is logged in is not needed, and limits would be old soon. current is
// the account of the session, nil when it is not known.
func (e *Env) contextText(current *ma.DetectedAccount) (string, error) {
	d, err := ma.Detect(e.Inputs(), ma.DetectOptions{NoLogins: true})
	if err != nil {
		var known *ma.Error
		if errors.As(err, &known) && known.Code == ma.CodeClaudeNotFound {
			return "", nil
		}
		return "", err
	}
	known := current != nil
	if !known {
		current = &ma.DetectedAccount{}
	}
	var others []string
	for _, a := range d.Accounts {
		switch {
		case a.Key == current.Key:
		case a.Name == "":
			others = append(others, a.Label)
		default:
			names := strings.ReplaceAll(calledBy(a.Name, a.Aliases), ", ", " or ")
			others = append(others, names+" ("+e.tilde(a.ConfigDir)+")")
		}
	}
	if len(others) == 0 || !known && len(others) == 1 {
		return "", nil
	}
	dir := e.tilde(current.ConfigDir)
	throughSlot := e.Vars[ma.EnvConfigDir] == "" && d.Default != nil && d.Default.Key == current.Key && current.Name != ma.DefaultName
	var b strings.Builder
	line := func(s string) { b.WriteString("\n- " + s) }
	b.WriteString("This machine has several Claude Code accounts, each with its own config directory:")
	switch {
	case !known:
		line("It is not known on which of them this session runs.")
	case current.Name == "":
		line("This session runs in " + dir + ", which is not one of the named accounts.")
	case throughSlot:
		line("This session runs on the account \"" + current.Name + "\", through ~/.claude, which links to the active account.")
	default:
		line("This session runs on the account \"" + current.Name + "\". Its settings, history and sessions are in " + dir + ".")
	}
	line("Other accounts: " + strings.Join(others, ", ") + ".")
	line("`ccma status` shows logins and limits. `ccma find <session-id>` and `ccma sessions` look for sessions in every account.")
	line("Never copy credentials between accounts, and never set CLAUDE_CONFIG_DIR to ~/.claude. Switch accounts or move sessions only when the user asks.")
	if s := e.installedSkill(current.ConfigDir); s != "" {
		line("Load the skill `" + s + "` before you work with another account or its sessions.")
	}
	return b.String(), nil
}

// installedSkill is the name Claude can load the skill by, empty when it is not installed: in the
// plugin that runs this hook, else in the skills folder of the session's config directory.
func (e *Env) installedSkill(configDir string) string {
	file := filepath.Join("skills", skillName, "SKILL.md")
	if root := e.Vars["CLAUDE_PLUGIN_ROOT"]; root != "" && exists(filepath.Join(root, file)) {
		return pluginName + ":" + skillName
	}
	if configDir != "" && exists(filepath.Join(configDir, file)) {
		return skillName
	}
	return ""
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// tilde shortens a path below the home directory.
func (e *Env) tilde(path string) string {
	if rest, ok := strings.CutPrefix(filepath.Clean(path), e.Home+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rest)
	}
	return path
}
