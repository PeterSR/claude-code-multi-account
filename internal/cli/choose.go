package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// choice is the account a directory leads to and where a next one comes from.
type choice struct {
	name       string // empty: CLAUDE_CONFIG_DIR is not an account, leave the environment alone
	why        string
	bound      bool     // a claim, a marker or the environment decided, not the active account
	candidates []string // the ordered list of the binding
	pool       string
	model      string // the model claude will use, as far as it is known
	warning    string
}

// resolveOptions are for launches by this tool: a shell hook's own export is recomputed, and account
// files in git working trees count only when the user opts in.
func (e *Env) resolveOptions() ma.ResolveOptions {
	return ma.ResolveOptions{IgnoreHookEnv: true, TrustRepoMarkers: e.Vars["CLAUDE_CODE_MULTI_ACCOUNT_CLI_TRUST_REPO_MARKERS"] == "1"}
}

// choose applies the spec's addressing (A4) to the current directory: environment, claims and
// markers, then the active account. Among several candidates the first available one is taken. When
// all are limited the first is used with a warning: a limit is advice, not a refusal. args are those
// for claude, which can name the model.
func (e *Env) choose(args []string) (*choice, error) {
	in, now := e.Inputs(), e.Clock.Now()
	res, err := ma.Resolve(in, e.resolveOptions())
	if err != nil {
		return nil, err
	}
	c := &choice{why: describeSource(res), bound: res.Source != ma.SourceDefault, candidates: e.allKnown(res.Candidates)}
	var first string
	var pick *ma.PickResult
	switch {
	case res.Pool != nil:
		c.pool = *res.Pool
		return e.choosePool(c, args)
	case res.Account == nil:
		return c, nil
	default:
		first = *res.Account
		if res.AliasOf != nil {
			first = *res.AliasOf // the slot account, by its real name, so the launch is pinned
		}
		c.model = e.launchModel(first, args)
		if len(res.Candidates) < 2 {
			c.name = first
			return c, nil
		}
		pick, err = ma.PickFrom(in, res.Candidates, now, e.modelKey(c.model))
	}
	if err != nil {
		return nil, err
	}
	if pick.Account == nil {
		c.name, c.warning = first, "every account listed for this directory is limited; using "+first
		return c, nil
	}
	c.name = e.known(*pick.Account)
	if c.name != first {
		c.why += "; " + first + " is " + e.availability(first, c.model)
	}
	return c, nil
}

// allKnown turns the references of a list into names. One that leads nowhere stays as it is.
func (e *Env) allKnown(refs []string) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = e.known(r)
	}
	return out
}

func (e *Env) choosePool(c *choice, args []string) (*choice, error) {
	in := e.Inputs()
	m, err := ma.PoolMembers(in, c.pool)
	if err != nil {
		return nil, err
	}
	if len(m.Members) == 0 {
		return nil, fmt.Errorf("no account is in pool %q", c.pool)
	}
	c.model = e.launchModel(m.Members[0], args)
	pick, err := ma.Pick(in, c.pool, e.Clock.Now(), e.modelKey(c.model))
	if err != nil {
		return nil, err
	}
	if pick.Account != nil {
		c.name = *pick.Account
		return c, nil
	}
	c.name = m.Members[0]
	c.warning = fmt.Sprintf("every account of pool %s is limited; using %s", c.pool, c.name)
	return c, nil
}

func describeSource(r *ma.Resolution) string {
	at := str(r.MatchedPath, "")
	switch r.Source {
	case ma.SourceMarkerFile:
		return "set by " + at
	case ma.SourceClaim:
		return "claims " + at
	case ma.SourceEnv:
		return "set by " + ma.EnvMultiAccount
	case ma.SourceConfigDir:
		return "set by " + ma.EnvConfigDir
	}
	return "active account, this directory has no account of its own"
}

// limitedUntil is when the account is next available for a model, zero when it is now.
func (e *Env) limitedUntil(name, model string) time.Time {
	r, err := ma.AvailableAt(e.Inputs(), name, e.Clock.Now(), e.modelKey(model))
	if err != nil || r.AvailableAt == nil {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, *r.AvailableAt)
	return t
}

func (e *Env) availability(name, model string) string {
	if _, err := ma.AvailableAt(e.Inputs(), name, e.Clock.Now(), ""); err != nil {
		var me *ma.Error
		if errors.As(err, &me) {
			return "unusable (" + me.Code + ")"
		}
		return "unusable"
	}
	if t := e.limitedUntil(name, model); !t.IsZero() {
		return "limited until " + e.when(t)
	}
	return "available"
}

// when renders an instant for people: a clock time today, a weekday within a week, else a date.
func (e *Env) when(t time.Time) string {
	l, n := t.Local(), e.Clock.Now().Local()
	switch {
	case l.Format("2006-01-02") == n.Format("2006-01-02"):
		return l.Format("15:04")
	case l.Sub(n) >= 0 && l.Sub(n) < 6*24*time.Hour:
		return l.Format("Mon 15:04")
	}
	return l.Format("Jan 2 15:04")
}

// next picks the account to continue on after current: the directory's list or pool when current
// is part of it, else every other logged-in account. Empty when there is none for the model.
func (e *Env) next(c *choice, current, model string) (string, error) {
	in, now, key := e.Inputs(), e.Clock.Now(), e.modelKey(model)
	var r *ma.PickResult
	var err error
	switch {
	case c != nil && c.pool != "":
		r, err = ma.Next(in, c.pool, current, now, key)
	case c != nil && len(c.candidates) > 1 && slices.Contains(c.candidates, current):
		r, err = ma.NextFrom(in, c.candidates, current, now, key)
	default:
		list, lerr := ma.List(in)
		if lerr != nil {
			return "", lerr
		}
		var names []string
		for _, a := range list.Accounts {
			if a.State == ma.StateOK && a.AliasOf == nil && (a.HasGlobalConfig || a.Name == current) {
				names = append(names, a.Name)
			}
		}
		r, err = ma.NextFrom(in, names, current, now, key)
	}
	if err != nil || r.Account == nil || *r.Account == current {
		return "", err
	}
	return *r.Account, nil
}

// choiceFor is the choice for an account named by the user. The directory's list or pool still
// says what comes next when the account is part of it.
func (e *Env) choiceFor(name string) *choice {
	out := &choice{name: name, bound: true, why: "asked for"}
	c, err := e.choose(nil)
	if err != nil {
		return out
	}
	if c.pool != "" {
		if m, err := ma.PoolMembers(e.Inputs(), c.pool); err == nil && slices.Contains(m.Members, name) {
			out.pool = c.pool
		}
	} else if slices.Contains(c.candidates, name) {
		out.candidates = c.candidates
	}
	return out
}

func cmdWhich(e *Env, args []string) int {
	if len(args) != 0 {
		e.errorf("usage: ccma which")
		return 2
	}
	in := e.Inputs()
	res, err := ma.Resolve(in, e.resolveOptions())
	if err != nil {
		return e.fail(err)
	}
	c, err := e.choose(nil)
	if err != nil {
		return e.fail(err)
	}
	if c.name == "" {
		e.printf("no account: CLAUDE_CONFIG_DIR is %s", str(res.ConfigDir, "unknown"))
	} else {
		e.printf("%s (%s)", c.name, c.why)
	}
	options := c.candidates
	if c.pool != "" {
		if m, err := ma.PoolMembers(in, c.pool); err == nil {
			options = m.Members
		}
	}
	if len(options) > 1 {
		for _, o := range options {
			e.printf("  %s: %s", o, e.availability(o, c.model))
		}
	} else if c.name != "" {
		e.printf("  %s", e.availability(c.name, c.model))
	}
	if c.warning != "" {
		e.printf("warning: %s", c.warning)
	}
	if len(res.OverriddenBy) > 0 {
		e.printf("warning: the login is replaced by %s", strings.Join(res.OverriddenBy, ", "))
	}
	for _, m := range res.IgnoredMarkers {
		e.printf("ignored: %s is inside a git working tree; use ccma claim instead", m)
	}
	return 0
}
