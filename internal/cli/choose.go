package cli

import (
	"cmp"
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

// stopped is an error with what the user can do about it.
type stopped struct {
	err   *ma.Error
	lines []string
}

func (s *stopped) Error() string { return s.err.Error() }
func (s *stopped) Unwrap() error { return s.err }

// startable is an account that can be started, for an example: preferred when it is one, empty for none.
func (e *Env) startable(preferred string) string {
	d, err := ma.Detect(e.Inputs(), ma.DetectOptions{NoLogins: true})
	if err != nil {
		return ""
	}
	first := ""
	for _, a := range d.Accounts {
		if a.Name != "" && (a.Name == preferred || slices.Contains(a.Aliases, preferred)) {
			return a.Name
		}
		first = cmp.Or(first, a.Name)
	}
	return first
}

func (e *Env) runOnce(name string) []string {
	if name == "" {
		return nil
	}
	return []string{"  `ccma run " + name + "` starts " + name + " this one time"}
}

// chooseHere is choose for a launch in the current directory. When nothing claims the directory as far
// as can be seen, but an account that cannot be read may, that is an error: the claim is written in the
// account, and another one must not be started without a word.
func (e *Env) chooseHere(args []string) (*choice, error) {
	c, err := e.choose(args)
	if err != nil || c.bound {
		return c, err
	}
	const instead = ", so whether it claims this directory is not known; `ccma run <account>` starts the one you name"
	l, err := ma.LaunchEnv(e.Inputs(), e.resolveOptions())
	var le *ma.Error
	if errors.As(err, &le) && le.Code == ma.CodeIOError {
		dir := cmp.Or(le.Path, e.Home)
		return nil, &stopped{
			err:   &ma.Error{Code: le.Code, Message: e.tilde(dir) + " cannot be listed, so accounts may be missing"},
			lines: append([]string{"One of them may be the account for this directory, so none is started. What you can do:", "  make " + e.tilde(dir) + " readable"}, e.runOnce(e.startable(c.name))...),
		}
	}
	if err != nil {
		return nil, err
	}
	for _, w := range l.Warnings {
		if w.Code == ma.WarnMarkerUnknown || w.Code == ma.WarnCwdUnavailable {
			e.errorf("warning: %s %s", w.Message, e.tilde(w.Path))
		}
	}
	d, err := ma.Detect(e.Inputs(), ma.DetectOptions{NoLogins: true})
	if err != nil {
		return c, nil // Claude Code has not been used here
	}
	seen := map[string]bool{}
	for _, u := range d.Unavailable {
		if u.Name == c.name {
			seen[u.Key] = true // the one that would run
		}
	}
	for _, u := range d.Unavailable {
		if seen[u.Key] || u.Name == "" || u.Name == u.Home {
			continue // only an account with a name can claim
		}
		seen[u.Key] = true
		at := u.Name + " (" + e.tilde(u.ConfigDir) + ")"
		switch u.State {
		case ma.StateDangling:
			e.errorf("warning: %s leads nowhere%s", at, instead)
		case ma.StateConflict:
			e.errorf("warning: %s means two directories%s", at, instead)
		default:
			dir := e.tilde(u.ConfigDir)
			s := &stopped{err: &ma.Error{Code: ma.CodeAccountUnavailable, Message: at + " cannot be read"}, lines: []string{
				"It may be the account for this directory, so no other one is started. What you can do:",
				"  make " + dir + " readable, or remove it if you do not need it"}}
			if name := e.startable(c.name); name != "" {
				s.lines = append(s.lines, "  `ccma claim "+name+" ~` uses "+name+" for good, for everything below your home directory; give another directory in place of ~ for less")
				s.lines = append(s.lines, e.runOnce(name)...)
			}
			return nil, s
		}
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
	c, err := e.chooseHere(nil)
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
	overridden := slices.DeleteFunc(res.OverriddenBy, func(k string) bool { return k == ma.EnvSecureStorageConfigDir })
	if a, err := e.find(c.name); c.name != "" && err == nil {
		overridden = a.OverriddenBy
	}
	if len(overridden) > 0 {
		e.printf("warning: the login is replaced by %s", strings.Join(overridden, ", "))
	}
	if _, set := e.Vars[ma.EnvSecureStorageConfigDir]; set {
		e.printf("%s is not passed on: with it every account would use one login", ma.EnvSecureStorageConfigDir)
	}
	for _, m := range res.IgnoredMarkers {
		e.printf("ignored: %s is inside a git working tree; use ccma claim instead", m)
	}
	return 0
}
