package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func cmdLimits(e *Env, args []string) int {
	if len(args) == 0 {
		e.errorf("usage: ccma limits statusline [-- cmd args] | ccma limits hook")
		return 2
	}
	switch args[0] {
	case "statusline":
		return limitsStatusline(e, args[1:])
	case "hook":
		return limitsHook(e)
	}
	e.errorf("usage: ccma limits statusline [-- cmd args] | ccma limits hook")
	return 2
}

func (e *Env) statuslineDir() string {
	return filepath.Join(ma.OSDirs(e.Inputs()).State, "statusline")
}

// storePayload writes the payload for a session by a temporary sibling and a rename (B5).
func (e *Env) storePayload(sessionID string, data []byte) error {
	dir := e.statuslineDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, sessionID+".json"), data)
}

// loadPayload returns the stored payload of a session, nil when there is none.
func (e *Env) loadPayload(sessionID string) any {
	b, err := os.ReadFile(filepath.Join(e.statuslineDir(), sessionID+".json"))
	if err != nil {
		return nil
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	return v
}

// runningAccount is the account this process runs under, from its environment. A default that is
// really the active slot account is reported under that name.
func (e *Env) runningAccount() (string, error) {
	in := e.Inputs()
	res, err := ma.Resolve(in, ma.ResolveOptions{})
	if err != nil {
		return "", err
	}
	if res.Account == nil {
		return "", errNoAccount
	}
	name := *res.Account
	if name == ma.DefaultName {
		if s, err := ma.Slot(in); err == nil && s.Name != nil {
			name = *s.Name
		}
	}
	return name, nil
}

type simpleErr string

func (s simpleErr) Error() string { return string(s) }

const errNoAccount = simpleErr("no account resolved")

func (e *Env) record(entries []ma.LimitEntry) {
	if len(entries) == 0 {
		return
	}
	name, err := e.runningAccount()
	if err != nil {
		e.errorf("ccma: cannot resolve the account: %v", err)
		return
	}
	for _, en := range entries {
		en.UpdatedBy = "ccma"
		if _, err := ma.MarkLimited(e.Inputs(), name, en); err != nil {
			e.errorf("ccma: cannot record limit for %s: %v", name, err)
		}
	}
}

func sessionOf(v any) string {
	if m, ok := v.(map[string]any); ok {
		if s, ok := m["session_id"].(string); ok && sessionIDRe.MatchString(s) {
			return s
		}
	}
	return ""
}

// limitsStatusline never fails loudly: whatever goes wrong is noted on stderr and the exit code is 0.
func limitsStatusline(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 0 {
		e.errorf("usage: ccma limits statusline [-- cmd args]")
		return 0
	}
	stdin, err := io.ReadAll(e.Stdin)
	if err != nil {
		e.errorf("ccma: cannot read stdin: %v", err)
	}
	var payload any
	if json.Unmarshal(stdin, &payload) == nil {
		if sid := sessionOf(payload); sid != "" {
			if err := e.storePayload(sid, stdin); err != nil {
				e.errorf("ccma: cannot store the payload: %v", err)
			}
		}
		e.record(ma.LimitFromStatusLine(payload, e.Clock.Now()))
	}
	if len(p.Rest) > 0 {
		err := e.Run(RunSpec{
			Path: p.Rest[0], Args: p.Rest[1:], Env: environ(e.Vars, nil, nil),
			Stdin: bytes.NewReader(stdin), Stdout: e.Stdout, Stderr: e.Stderr,
		})
		if err != nil {
			e.errorf("ccma: status line command: %v", err)
		}
	}
	return 0
}

func limitsHook(e *Env) int {
	stdin, err := io.ReadAll(e.Stdin)
	if err != nil {
		e.errorf("ccma: cannot read stdin: %v", err)
		return 0
	}
	var input any
	if json.Unmarshal(stdin, &input) != nil {
		e.errorf("ccma: hook input is not JSON")
		return 0
	}
	var last any
	if sid := sessionOf(input); sid != "" {
		last = e.loadPayload(sid)
	}
	e.record(ma.LimitFromStopFailure(input, last, e.Clock.Now()))
	return 0
}
