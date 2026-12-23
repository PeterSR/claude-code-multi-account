package cli

import (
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
	return m.Move(e, ma.SessionRef{Account: from.Account.Name, SessionID: h.id}, target, yes, p.Bools["allow-org-change"])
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
		e.errorf("session %s is in %s; say which one to move, for example %s:%s", h.id, strings.Join(names, " and "), names[0], h.id)
	case unnamed != "":
		e.errorf("session %s is in %s, an account without a name, so it cannot be moved", h.id, unnamed)
	default:
		e.errorf("session %s is already in %s, and in no other account", h.id, target)
	}
	return nil
}

// mayCarry looks at the copies that stay behind. One that runs is a reason to stop. A newer one in an account
// without a name cannot be moved: the older one goes only when the user named its account or says so now, and
// then needs no second question.
func (e *Env) mayCarry(h *held, from ma.SessionCopy, target string, named, yes bool) (answered, ok bool) {
	s := from.Account.Name + ":" + h.id
	newer := ""
	for _, c := range h.copies() {
		at := e.shown(c.Account.Name, c.Account.ConfigDir)
		if st := c.Session.Status; c.Account.Key != from.Account.Key && c.Account.Name != target && (st == ma.SessionLive || st == ma.SessionUnknown) {
			e.errorf("%s:%s is running, or may be; stop it first (ccma status lists it)", at, h.id)
			return yes, false
		}
		if c.Account.Name == "" && newer == "" && c.Session.Mtime > from.Session.Mtime {
			newer = at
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
	e.errorf("nothing was moved; `ccma resume %s` goes on with the newer copy, `ccma move %s %s` moves the older one", h.id, s, target)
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
	plan, err := ma.PlanMove(in, s, target)
	if err != nil {
		return nil, e.fail(err)
	}
	switch plan.SourceStatus {
	case "live":
		e.errorf("%s is running; stop it first (ccma status lists it)", s)
		return nil, 1
	case "unknown":
		e.errorf("%s may be running (its process cannot be checked); stop it first", s)
		return nil, 1
	}
	switch plan.TargetStatus {
	case "live":
		e.errorf("%s has its own copy of this session running; stop it first", target)
		return nil, 1
	case "unknown":
		e.errorf("%s has a copy of this session that may be running; stop it first", target)
		return nil, 1
	}
	switch plan.TargetHolds {
	case "diverged":
		e.errorf("%s already holds a different, continued copy of this session; nothing was moved", target)
		return nil, 1
	case "other":
		e.errorf("%s already holds files of this session but no transcript to compare; nothing was moved", target)
		return nil, 1
	}
	if plan.CrossesOrg != ma.TriFalse {
		if !e.orgConsent(e.organizations(s, target, plan.CrossesOrg), target, "Its admins may be able to read the whole history once it continues there.",
			"Move it to "+target+" anyway?", allowOrg) {
			e.errorf("not moved; pass --allow-org-change to move without asking")
			return nil, 1
		}
	} else if !e.confirm(question, yes) {
		e.errorf("not moved")
		return nil, 1
	}
	res, err := ma.MoveSession(in, s, target, ma.MoveOptions{})
	if err != nil {
		return nil, e.fail(err)
	}
	return res, 0
}

// organizations are those of a move, to ask with. The plan of the library says only whether they differ.
func (e *Env) organizations(s, target string, crosses ma.Tri) *ma.Organizations {
	if f, err := ma.FindSession(e.Inputs(), s, ma.FindSessionOptions{NoLogins: true}); err == nil && f != nil {
		if orgs, err := ma.OrganizationsOf(e.Inputs(), f.Session, target); err == nil && orgs.Crosses == crosses {
			return orgs
		}
	}
	return &ma.Organizations{Crosses: crosses}
}

// orgConsent asks before a conversation reaches another organization than it has been sent to. It
// is true without a question when it does not.
func (e *Env) orgConsent(orgs *ma.Organizations, target, consequence, question string, allowed bool) bool {
	called := func(o *ma.Organization) string {
		if o == nil {
			return ""
		}
		return " (" + str(o.Name, o.UUID) + ")"
	}
	switch orgs.Crosses {
	case ma.TriFalse:
		return true
	case ma.TriTrue:
		e.printf("%s belongs to another organization%s than this conversation has been sent to%s.", target, called(orgs.To), called(orgs.From))
	default:
		e.printf("%s may belong to another organization (it cannot be told) than this conversation has been sent to%s.", target, called(orgs.From))
	}
	e.printf("%s", consequence)
	return allowed || e.confirm(question, false)
}
