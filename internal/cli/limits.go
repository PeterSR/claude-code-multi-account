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

// hookAccount is the account of the session that payload, the input of a hook or status line, comes from. Claims, markers
// and CLAUDE_CODE_MULTI_ACCOUNT say nothing about it, since claude obeys only CLAUDE_CONFIG_DIR.
func (e *Env) hookAccount(payload any, opts ma.DetectOptions) (*ma.DetectedAccount, error) {
	h, err := ma.AccountOfHook(e.Inputs(), payload, opts)
	if err == nil && h.Account == nil {
		err = fmt.Errorf("cannot tell which account this session runs on (%s)", h.Reason)
	}
	if err != nil {
		return nil, err
	}
	return h.Account, nil
}

// recordHere notes limits for the login of the session that payload comes from. find gets the account. Nothing is
// recorded when something else than that login is billed, or may be.
func (e *Env) recordHere(payload any, find func(ma.Inputs, *ma.DetectedAccount) []ma.LimitEntry) {
	in := e.Inputs()
	a, err := e.hookAccount(payload, ma.DetectOptions{})
	if err != nil {
		e.errorf("ccma: %v", err)
		return
	}
	if a.OverriddenBy == nil || len(a.OverriddenBy) > 0 {
		return // nil: Claude Code hides its environment, so nobody knows
	}
	entries := find(in, a)
	if len(entries) == 0 {
		return
	}
	var known []ma.LimitInfo
	if r, err := ma.LimitsFor(in, a); err == nil {
		known = r.Limits
	}
	e.recordNew(known, entries, a.ConfigDir, func(in ma.Inputs, en ma.LimitEntry) error {
		_, err := ma.MarkLimitedFor(in, a, en)
		return err
	})
}

// recordNew records the entries that known does not hold yet. who names the account in a note
// about a failure.
func (e *Env) recordNew(known []ma.LimitInfo, entries []ma.LimitEntry, who string, mark func(ma.Inputs, ma.LimitEntry) error) {
	in := e.Inputs()
	if in.LockWait > limitsLockWait || in.LockWait == 0 {
		in.LockWait = limitsLockWait // a status line must not hang behind a held lock
	}
	for _, en := range entries {
		en.UpdatedBy = "claude-code-multi-account"
		if alreadyRecorded(known, en) {
			continue
		}
		if err := mark(in, en); err != nil {
			e.errorf("ccma: cannot record limit for %s: %v", who, err)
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
			Path: p.Rest[0], Args: p.Rest[1:], Env: environ(e.Vars),
			Stdin: bytes.NewReader(stdin), Stdout: e.Stdout, Stderr: e.Stderr,
		})
		if err != nil {
			e.errorf("ccma: status line command: %v", err)
		}
	}
	var payload any
	if json.Unmarshal(stdin, &payload) != nil {
		return 0
	}
	// most repaints have none, and then nothing has to be looked up
	if entries := ma.LimitFromStatusLine(payload, e.Clock.Now()); len(entries) > 0 {
		e.recordHere(payload, func(ma.Inputs, *ma.DetectedAccount) []ma.LimitEntry { return entries })
	}
	return 0
}

// recordFromUsage records the limits that the usage of the account shows, whoever provides it.
func (e *Env) recordFromUsage(a *ma.DetectedAccount) {
	in := e.Inputs()
	u, err := ma.UsageFor(in, a)
	if err != nil {
		return
	}
	var known []ma.LimitInfo
	if r, err := ma.LimitsFor(in, a); err == nil {
		known = r.Limits
	}
	e.recordNew(known, ma.LimitFromUsage(u, e.Clock.Now()), a.Label, func(in ma.Inputs, en ma.LimitEntry) error {
		_, err := ma.MarkLimitedFor(in, a, en)
		return err
	})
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
	e.recordHere(input, func(in ma.Inputs, a *ma.DetectedAccount) []ma.LimitEntry {
		u, err := ma.UsageFor(in, a)
		if err != nil {
			e.errorf("ccma: cannot read the usage: %v", err)
			return nil
		}
		return ma.LimitFromUsage(u, e.Clock.Now())
	})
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
