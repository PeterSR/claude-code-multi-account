package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// Claude Code names the limit of one model by a short key such as "fable", and does not say which
// model ids it covers. The spec leaves that to the tool. This one takes a key that is a word of the
// model's name: "fable" covers claude-fable-5-2 and fable[1m]. Only keys of recorded limits count,
// so a model nobody recorded a limit for is under the limits of all models alone.

// modelKey is what recorded limits call the model, or "" when none is about it.
func (e *Env) modelKey(model string) string {
	if model == "" {
		return ""
	}
	in := e.Inputs()
	accounts, err := ma.SelectAccounts(in, nil, ma.DetectOptions{NoLogins: true})
	if err != nil {
		return ""
	}
	key := ""
	for _, a := range accounts {
		r, err := ma.LimitsFor(in, a)
		if err != nil {
			continue
		}
		for _, l := range r.Limits {
			if u, ok := ma.ParseInstant(l.Until); !ok || !u.After(e.Clock.Now()) || l.Model == nil {
				continue
			}
			if keyCovers(*l.Model, model) && len(*l.Model) > len(key) {
				key = *l.Model
			}
		}
	}
	return key
}

func keyCovers(key, model string) bool {
	key, model = strings.ToLower(key), strings.ToLower(model)
	if key == model {
		return true
	}
	for _, w := range strings.FieldsFunc(model, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if w == key {
			return true
		}
	}
	return false
}

// launchModel is the model claude would start with under an account, as far as it is said: its
// arguments, ANTHROPIC_MODEL, then the account's settings. Empty when none of them names one.
func (e *Env) launchModel(account string, args []string) string {
	model := ""
	for i, a := range args {
		if a == "--" {
			break
		}
		if v, ok := strings.CutPrefix(a, "--model="); ok {
			model = v
		} else if a == "--model" && i+1 < len(args) {
			model = args[i+1]
		}
	}
	if model == "" {
		model = e.Vars["ANTHROPIC_MODEL"]
	}
	if model != "" || account == "" {
		return model
	}
	a, err := e.find(account)
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(a.ConfigDir, "settings.json"))
	if err != nil {
		return ""
	}
	var s struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(b, &s) != nil {
		return ""
	}
	return s.Model
}

// transcriptTail is how much of the end of a transcript is searched for the model.
const transcriptTail = 4 << 20

// sessionModel is the model that last answered in a session, or "" when that is not found. It can
// differ from the one claude started with, because /model changes it.
func (e *Env) sessionModel(a *ma.DetectedAccount, id string) string {
	locs, err := ma.LocateSessionWith(e.Inputs(), id, ma.LocateOptions{Accounts: []ma.AccountPlace{a}, NoScan: true})
	if err != nil || len(locs) == 0 {
		return ""
	}
	return lastModel(locs[0].TranscriptPath)
}

func lastModel(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > transcriptTail {
		if _, err := f.Seek(-transcriptTail, io.SeekEnd); err != nil {
			return ""
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, transcriptTail))
	if err != nil {
		return ""
	}
	lines := bytes.Split(b, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if !bytes.Contains(lines[i], []byte(`"model"`)) {
			continue
		}
		var d struct {
			Type      string `json:"type"`
			Sidechain bool   `json:"isSidechain"`
			Message   struct {
				Model string `json:"model"`
			} `json:"message"`
		}
		// "<synthetic>" is what Claude Code writes for its own notes, such as the one about a limit
		if json.Unmarshal(lines[i], &d) == nil && d.Type == "assistant" && !d.Sidechain && d.Message.Model != "" && d.Message.Model != "<synthetic>" {
			return d.Message.Model
		}
	}
	return ""
}
