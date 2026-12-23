package cli

import (
	"strings"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// maxHops bounds how often one `ccma run` carries on to another account.
const maxHops = 10

// SpawnSpec describes a claude that this tool waits for.
type SpawnSpec struct {
	Path string
	Argv []string
	Env  []string
	Dir  string
}

// launch is one supervised claude.
type launch struct {
	account string // its name, empty when it has none
	// configDir says which account it is when it has no name
	configDir string
	args      []string
	dir       string // empty: the current directory
	from      *choice
}

// supervise runs claude as a child and waits. When the account ran out during the run it offers to
// continue the session on the next account, and so on. The exit code is that of the last claude.
func (e *Env) supervise(l launch) int {
	for hop := 0; ; hop++ {
		a, err := e.launched(l)
		if err != nil {
			return e.fail(err)
		}
		path, argv, environ, err := e.claudeCommand(a.LaunchEnv, l.args)
		if err != nil {
			e.errorf("error: %v", err)
			return 127
		}
		before, _ := ma.LimitsFor(e.Inputs(), a)
		start := e.Clock.Now()
		watch := e.watchSession(a)
		code, signaled, err := e.Spawn(SpawnSpec{Path: path, Argv: argv, Env: environ, Dir: l.dir}, watch.start)
		id := watch.stop()
		if err != nil {
			e.errorf("error: %v", err)
			return 127
		}
		if signaled || hop >= maxHops {
			return code // stopped from outside: never start another one
		}
		if len(a.OverriddenBy) > 0 {
			return code // it did not run on the account's login, so that login's limits say nothing
		}
		e.recordFromUsage(a)
		if a.Name == "" {
			return code // the library moves sessions only between accounts with a name
		}
		if id == "" {
			id = e.sessionSince(a, start)
		}
		if id == "" {
			return code
		}
		model := e.sessionModel(a, id)
		if model == "" {
			model = e.launchModel(l.account, l.args)
		}
		until := e.limitedUntil(l.account, model)
		if until.IsZero() || (before != nil && limitedBy(before.Limits, model, start)) {
			return code // not limited, or the user already chose to run it while limited
		}
		next, ok := e.offer(l, id, model, until)
		if !ok {
			return code
		}
		l = *next
	}
}

// launched is the account that a launch is for, looked up again for every start.
func (e *Env) launched(l launch) (*ma.DetectedAccount, error) {
	if l.account != "" {
		return e.find(l.account)
	}
	return ma.AccountAt(e.Inputs(), l.configDir, ma.DetectOptions{})
}

// limitedBy reports whether one of the limits holds the model back at now.
func limitedBy(limits []ma.LimitInfo, model string, now time.Time) bool {
	for _, l := range limits {
		if u, ok := ma.ParseInstant(l.Until); ok && u.After(now) && (l.Model == nil || keyCovers(*l.Model, model)) {
			return true
		}
	}
	return false
}

// offer asks whether to continue the session on the next account and moves it there.
func (e *Env) offer(l launch, id, model string, until time.Time) (*launch, bool) {
	e.errorf("%s is limited until %s.", l.account, e.when(until))
	next, err := e.next(l.from, l.account, model)
	if err != nil {
		e.fail(err)
		return nil, false
	}
	if next == "" {
		e.errorf("no other account is available")
		return nil, false
	}
	res, code := e.moveSession(l.account+":"+id, next, "Continue this session as "+next+"?", false, false)
	if code != 0 {
		return nil, false
	}
	return resumed(res, next, nil, l.from), true
}

func resumed(res *ma.MoveResult, account string, extra []string, from *choice) *launch {
	l := &launch{account: account, args: append(append([]string{}, res.Resume.Args...), extra...), from: from}
	if res.Resume.Cwd != nil {
		l.dir = *res.Resume.Cwd
	}
	return l
}

// cmdContinue moves the newest session of this directory to another account and resumes it there.
func cmdContinue(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"yes", "allow-org-change"}, []string{"from"})
	if err != nil || len(p.Pos) > 1 {
		e.errorf("usage: ccma continue [account] [--from account] [--yes] [--allow-org-change] [-- args]")
		return 2
	}
	if !e.Terminal {
		e.errorf("continue starts claude and needs a terminal; use ccma move instead")
		return 1
	}
	in := e.Inputs()
	rows, err := ma.SessionsForAll(in, e.Cwd)
	if err != nil {
		return e.fail(err)
	}
	from, id := p.Strs["from"], ""
	if from != "" {
		if from, err = e.account(from); err != nil {
			return e.fail(err)
		}
	}
	for _, r := range rows {
		if strings.HasPrefix(r.ID, "agent-") || (from != "" && r.Account != from) {
			continue // agent-: subagent transcripts of older versions
		}
		if r.Account == "" {
			e.errorf("skipping %s: its account %s has no name, so it cannot be moved", r.ID, e.shown("", r.ConfigDir))
			continue
		}
		from, id = r.Account, r.ID
		break
	}
	if id == "" {
		e.errorf("no session to continue in %s", e.Cwd)
		return 1
	}
	c := e.choiceFor(from)
	var target string
	if len(p.Pos) == 1 {
		if target, err = e.account(p.Pos[0]); err != nil {
			return e.fail(err)
		}
	} else {
		a, err := e.find(from)
		if err != nil {
			return e.fail(err)
		}
		if target, err = e.next(c, from, e.sessionModel(a, id)); err != nil {
			return e.fail(err)
		}
	}
	if target == "" {
		e.errorf("no other account is available")
		return 1
	}
	if !e.mayLaunch(target) {
		return 1
	}
	h := e.session(from + ":" + id)
	if h == nil {
		return 1
	}
	// the account was taken for the user unless --from names it
	h.asked, h.byFlag = p.Strs["from"] != "", true
	if e.running(h, target) || !e.mayMiss(h, h.SessionCopy) {
		return 1
	}
	yes, ok := e.mayCarry(h, h.SessionCopy, target, p.Strs["from"] != "", p.Bools["yes"])
	if !ok {
		return 1
	}
	res, code := e.moveSession(from+":"+id, target, "Continue the newest session here ("+from+":"+id+") as "+target+"?",
		yes, p.Bools["allow-org-change"])
	if code != 0 {
		return code
	}
	return e.supervise(*resumed(res, target, p.Rest, c))
}

// sessionSince is the newest session of this directory written since start, for when claude did
// not record its session id.
func (e *Env) sessionSince(a *ma.DetectedAccount, start time.Time) string {
	r, err := ma.SessionsForAccount(e.Inputs(), a, e.Cwd)
	if err != nil {
		return ""
	}
	for _, s := range r.Sessions { // newest first
		t, err := time.Parse(time.RFC3339Nano, s.Mtime)
		if err != nil || t.Before(start.Add(-2*time.Second)) {
			return ""
		}
		if !strings.HasPrefix(s.ID, "agent-") {
			return s.ID
		}
	}
	return ""
}

// sessionWatch follows the session id claude records for its pid; it changes on /clear and /resume.
type sessionWatch struct {
	e       *Env
	account *ma.DetectedAccount
	id      string
	quit    chan struct{}
	done    chan struct{}
}

func (e *Env) watchSession(a *ma.DetectedAccount) *sessionWatch {
	return &sessionWatch{e: e, account: a}
}

func (w *sessionWatch) read(pid int) {
	if r, err := ma.SessionOfPidFor(w.e.Inputs(), w.account, pid); err == nil && r.SessionID != nil && sessionIDRe.MatchString(*r.SessionID) {
		w.id = *r.SessionID
	}
}

func (w *sessionWatch) start(pid int) {
	w.quit, w.done = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(w.done)
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			w.read(pid)
			select {
			case <-t.C:
			case <-w.quit:
				w.read(pid)
				return
			}
		}
	}()
}

func (w *sessionWatch) stop() string {
	if w.quit != nil {
		close(w.quit)
		<-w.done
	}
	return w.id
}

// printMode reports a run that has no conversation to carry on.
func printMode(args []string) bool {
	for _, a := range args {
		if a == "-p" || a == "--print" || strings.HasPrefix(a, "--print=") {
			return true
		}
	}
	return false
}
