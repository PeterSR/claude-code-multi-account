package cli

import (
	"errors"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// cmdMove moves a session to another account (spec B8): plan, ask, hop, print the resume command.
func cmdMove(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"yes", "allow-org-change"}, nil)
	if err != nil || len(p.Pos) != 2 {
		e.errorf("usage: ccma move [account:]<session-id> <account> [--yes] [--allow-org-change]")
		return 2
	}
	target, err := e.account(p.Pos[1])
	if err != nil {
		return e.fail(err)
	}
	h := e.session(p.Pos[0])
	if h == nil {
		return 1
	}
	if e.running(h, target) {
		return 1
	}
	from := e.moveSource(h, target)
	if from == nil || !e.mayMiss(h, *from) {
		return 1
	}
	yes, ok := e.mayCarry(h, *from, target, h.asked, p.Bools["yes"])
	if !ok {
		return 1
	}
	m := e.Mover
	if m == nil {
		m = libMover{}
	}
	return m.Move(e, ma.SessionRef{Account: from.Account.Name, SessionID: h.ID}, target, yes, p.Bools["allow-org-change"])
}

// moveSource is the copy to move. A bare id stands for the one other account that holds the session:
// a move keeps the original, so several can, and then the user has to say which.
func (e *Env) moveSource(h *held, target string) *ma.SessionCopy {
	if h.asked && h.Account.Name != "" {
		return &h.SessionCopy
	}
	var from []*ma.SessionCopy
	var names []string
	unnamed := ""
	for _, c := range h.copies() {
		if c.Account.Name == "" {
			unnamed = e.shown("", c.Account.ConfigDir)
		} else if c.Account.Name != target {
			from, names = append(from, &c), append(names, c.Account.Name)
		}
	}
	switch {
	case len(from) == 1:
		return from[0]
	case len(from) > 1:
		e.errorf("session %s is in %s; say which one to move, for example %s:%s", h.ID, strings.Join(names, " and "), names[0], h.ID)
	case unnamed != "":
		e.errorf("session %s is in %s, an account without a name, so it cannot be moved", h.ID, unnamed)
	default:
		e.errorf("session %s is already in %s, and in no other account", h.ID, target)
	}
	return nil
}

// mayCarry looks for a newer copy in an account without a name, which cannot be moved: the older one goes only when
// the user named its account or says so now, and then needs no second question.
func (e *Env) mayCarry(h *held, from ma.SessionCopy, target string, named, yes bool) (answered, ok bool) {
	s := from.Account.Name + ":" + h.ID
	newer := ""
	for _, c := range h.copies() {
		if c.Account.Name == "" && newer == "" && c.Session.Mtime > from.Session.Mtime {
			newer = e.shown("", c.Account.ConfigDir)
		}
	}
	if newer == "" {
		return yes, true
	}
	e.errorf("a newer copy of %s is in %s, an account without a name, so that one cannot be moved", s, newer)
	if named {
		return yes, true
	}
	if !yes && e.confirm("Go on with the older copy in "+from.Account.Name+"?", false) {
		return true, true
	}
	e.errorf("nothing was moved; `ccma resume %s` goes on with the newer copy, `ccma move %s %s` moves the older one", h.ID, s, target)
	return yes, false
}

// libMover performs the move with the spec library.
type libMover struct{}

func (libMover) Move(e *Env, ref ma.SessionRef, target string, yes, allowOrg bool) int {
	s := ref.Account + ":" + ref.SessionID
	res, code := e.moveSession(s, target, "Move "+s+" to "+target+"?", yes, allowOrg)
	if code != 0 {
		return code
	}
	e.printf("moved %s to %s (%d files)", s, target, len(res.Copied))
	cmd := "claude " + strings.Join(res.Resume.Args, " ")
	if res.Resume.Cwd != nil {
		cmd = "cd " + shellQuote(*res.Resume.Cwd) + " && " + cmd
	}
	run := "ccma run " + target + " -- " + strings.Join(res.Resume.Args, " ")
	if res.Resume.Cwd != nil {
		run = "cd " + shellQuote(*res.Resume.Cwd) + " && " + run
	}
	e.printf("continue it with: %s", run)
	e.printf("or, once %s is active: %s", target, cmd)
	return 0
}

// moveSession checks a move, asks, and performs it. question is asked when the move stays within
// one organization. Another organization always needs its own answer, which yes does not give.
func (e *Env) moveSession(s, target, question string, yes, allowOrg bool) (*ma.MoveResult, int) {
	in := e.Inputs()
	_, id, _ := strings.Cut(s, ":")
	plan, err := ma.PlanMove(in, s, target)
	var le *ma.Error
	if errors.As(err, &le) && le.Code == ma.CodeConfigDirRedirected {
		e.errorf("%s, where ccma does not move a session (%s); nothing was moved", le.Message, e.tilde(le.Path))
		return nil, 1
	}
	if err != nil {
		return nil, e.fail(err)
	}
	// a status is unknown also when records of the account cannot be read, which the user can go past
	var unsure []string
	source, _, _ := strings.Cut(s, ":")
	for _, end := range []struct{ account, status string }{{source, plan.SourceStatus}, {target, plan.TargetStatus}} {
		if end.status == ma.SessionUnknown {
			a, err := e.find(end.account)
			if err != nil {
				return nil, e.fail(err)
			}
			if end.status, err = e.recorded(a, id); err != nil {
				return nil, e.fail(err)
			}
			if end.status == ma.SessionNone {
				unsure = append(unsure, a.ConfigDir)
			}
		}
		if e.busy(end.account+":"+id, end.status) {
			return nil, 1
		}
	}
	switch plan.TargetHolds {
	case "diverged":
		e.errorf("%s already holds a different, continued copy of this session; nothing was moved", target)
		return nil, 1
	case "other":
		e.errorf("%s already holds files of this session but no transcript to compare; nothing was moved", target)
		return nil, 1
	}
	if len(unsure) > 0 && !e.mayRun(id, unsure, unsure) {
		return nil, 1
	}
	if plan.CrossesOrg != ma.TriFalse {
		orgs := &ma.Organizations{Crosses: plan.CrossesOrg, Reason: plan.Reason, From: plan.From, To: plan.To}
		if !e.orgConsent(orgs, target, "Its admins may be able to read the whole history once it continues there.",
			"Move it to "+target+" anyway?", allowOrg) {
			e.errorf("not moved; pass --allow-org-change to move without asking")
			return nil, 1
		}
	} else if !e.confirm(question, yes) {
		e.errorf("not moved")
		return nil, 1
	}
	// Force goes past what cannot be read or checked, never past a session that is seen to run
	res, err := ma.MoveSession(in, s, target, ma.MoveOptions{Force: len(unsure) > 0})
	if err != nil {
		return nil, e.fail(err)
	}
	return res, 0
}

// orgConsent asks before a conversation reaches another organization than it has been sent to, or may do so.
func (e *Env) orgConsent(orgs *ma.Organizations, target, consequence, question string, allowed bool) bool {
	var others []string
	for _, o := range orgs.From {
		if orgs.To == nil || o.UUID != orgs.To.UUID {
			others = append(others, o.String())
		}
	}
	switch orgs.Reason {
	case "":
		e.printf("%s belongs to another organization (%s) than this conversation has been sent to (%s).", target, orgs.To, strings.Join(others, ", "))
	case ma.ReasonAccountUnknown:
		e.printf("%s may belong to another organization than this conversation has been sent to: nobody is signed in there, as far as can be seen.", target)
	case ma.ReasonAccountLoginReplaced:
		e.printf("%s may send this conversation to another organization than before: something, such as an API key or CLAUDE_CONFIG_DIR in its settings, replaces its login.", target)
	case ma.ReasonSessionLoginReplaced:
		e.printf("%s may belong to another organization than this conversation has been sent to: something, such as an API key, replaces the login of the account it is in.", target)
	default:
		e.printf("%s may belong to another organization than this conversation has been sent to: its transcript does not say everywhere which that was.", target)
	}
	if orgs.Reason != "" && len(others) > 0 {
		e.printf("It has been sent to %s.", strings.Join(others, ", "))
	}
	e.printf("%s", consequence)
	return allowed || e.confirm(question, false)
}
