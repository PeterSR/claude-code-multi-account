package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

const limitsUsage = `usage: ccma limits set <account> --until WHEN [--window W] [--model M]
       ccma limits clear <account> [--window W [--model M]]
       ccma limits statusline [-- cmd args]
       ccma limits hook`

func cmdLimits(e *Env, args []string) int {
	if len(args) == 0 {
		e.errorf("%s", limitsUsage)
		return 2
	}
	switch args[0] {
	case "statusline":
		return limitsStatusline(e, args[1:])
	case "hook":
		return limitsHook(e)
	case "set":
		return limitsSet(e, args[1:])
	case "clear":
		return limitsClear(e, args[1:])
	}
	e.errorf("%s", limitsUsage)
	return 2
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

// record notes limits for the account this process runs under.
func (e *Env) record(entries []ma.LimitEntry) {
	if len(entries) == 0 {
		return
	}
	name, err := e.runningAccount()
	if err != nil {
		e.errorf("ccma: cannot resolve the account: %v", err)
		return
	}
	e.recordFor(name, entries)
}

func (e *Env) recordFor(name string, entries []ma.LimitEntry) {
	if len(entries) == 0 {
		return
	}
	in := e.Inputs()
	if in.LockWait > limitsLockWait || in.LockWait == 0 {
		in.LockWait = limitsLockWait // a status line must not hang behind a held lock
	}
	var known []ma.LimitInfo
	if r, err := ma.Limits(in, name); err == nil {
		known = r.Limits
	}
	for _, en := range entries {
		en.UpdatedBy = "claude-code-multi-account"
		if alreadyRecorded(known, en) {
			continue
		}
		if _, err := ma.MarkLimited(in, name, en); err != nil {
			e.errorf("ccma: cannot record limit for %s: %v", name, err)
		}
	}
}

// limitsLockWait bounds how long `limits` commands wait for the account lock.
const limitsLockWait = 200 * time.Millisecond

// alreadyRecorded reports whether the state file holds an entry with this window, model and until.
func alreadyRecorded(known []ma.LimitInfo, en ma.LimitEntry) bool {
	for _, k := range known {
		if k.Window != en.Window {
			continue
		}
		if (k.Model == nil) != (en.Model == nil) || (k.Model != nil && *k.Model != *en.Model) {
			continue
		}
		if u, err := time.Parse(time.RFC3339, k.Until); err == nil && u.Equal(en.Until) {
			return true
		}
	}
	return false
}

// limitsStatusline never fails loudly: the user's own command runs first and its output is
// printed, then the limits are recorded. Whatever goes wrong, even a panic, is noted on stderr
// and the exit code is 0.
func limitsStatusline(e *Env, args []string) (code int) {
	defer func() {
		if r := recover(); r != nil {
			e.errorf("ccma: internal error: %v", r)
			code = 0
		}
	}()
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 0 {
		e.errorf("usage: ccma limits statusline [-- cmd args]")
		return 0
	}
	stdin, err := io.ReadAll(e.Stdin)
	if err != nil {
		e.errorf("ccma: cannot read stdin: %v", err)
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
	var payload any
	if json.Unmarshal(stdin, &payload) == nil {
		e.record(ma.LimitFromStatusLine(payload, e.Clock.Now()))
	}
	return 0
}

// recordFromUsage records the limits that the usage of the account shows, whoever provides it.
func (e *Env) recordFromUsage(name string) {
	if u, err := ma.Usage(e.Inputs(), name); err == nil {
		e.recordFor(name, ma.LimitFromUsage(u, e.Clock.Now()))
	}
}

// limitsHook handles a StopFailure hook. The hook says that a limit was met but not until when, so
// the usage is read. It always returns 0.
func limitsHook(e *Env) (code int) {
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
	var input any
	if json.Unmarshal(stdin, &input) != nil {
		e.errorf("ccma: hook input is not JSON")
		return 0
	}
	if m, ok := input.(map[string]any); !ok || m["error"] != "rate_limit" {
		return 0
	}
	name, err := e.runningAccount()
	if err != nil {
		e.errorf("ccma: cannot resolve the account: %v", err)
		return 0
	}
	e.recordFromUsage(name)
	return 0
}

// parseWhen reads an RFC 3339 instant or a duration from now: 5h, 90m, 2d.
func parseWhen(s string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n > 0 && n <= 366 {
			return now.AddDate(0, 0, n), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(d), nil
	}
	return time.Time{}, fmt.Errorf("cannot read %q; use a duration such as 5h or 2d, or a time such as 2026-12-21T14:00:00Z", s)
}

func modelFlag(p *parsed) *string {
	if m := p.Strs["model"]; m != "" {
		return &m
	}
	return nil
}

func limitsSet(e *Env, args []string) int {
	p, err := parseArgs(args, nil, []string{"until", "window", "model"})
	if err != nil || len(p.Pos) != 1 || p.Strs["until"] == "" {
		e.errorf("%s", limitsUsage)
		return 2
	}
	until, err := parseWhen(p.Strs["until"], e.Clock.Now())
	if err != nil {
		e.errorf("error: %v", err)
		return 2
	}
	if !until.After(e.Clock.Now()) {
		e.errorf("error: %s has already passed", p.Strs["until"])
		return 2
	}
	window := p.Strs["window"]
	if window == "" {
		window = "manual"
	}
	if _, err := ma.MarkLimited(e.Inputs(), p.Pos[0], ma.LimitEntry{Window: window, Model: modelFlag(p), Until: until, Reason: "manual", UpdatedBy: "claude-code-multi-account"}); err != nil {
		return e.fail(err)
	}
	e.printf("%s is limited until %s", p.Pos[0], e.when(until))
	return 0
}

func limitsClear(e *Env, args []string) int {
	p, err := parseArgs(args, nil, []string{"window", "model"})
	if err != nil || len(p.Pos) != 1 || (p.Strs["model"] != "" && p.Strs["window"] == "") {
		e.errorf("%s", limitsUsage)
		return 2
	}
	in, name := e.Inputs(), p.Pos[0]
	known, err := ma.Limits(in, name)
	if err != nil {
		return e.fail(err)
	}
	n := 0
	for _, l := range known.Limits {
		if w := p.Strs["window"]; w != "" && (l.Window != w || str(l.Model, "") != p.Strs["model"]) {
			continue
		}
		if _, err := ma.ClearLimited(in, name, l.Window, l.Model); err != nil {
			return e.fail(err)
		}
		n++
	}
	e.printf("cleared %d limit(s) of %s", n, name)
	return 0
}
