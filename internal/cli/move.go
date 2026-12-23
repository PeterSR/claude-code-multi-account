package cli

import (
	"slices"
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
	ref, code := e.moveSource(p.Pos[0], target)
	if code != 0 {
		return code
	}
	yes, ok := e.mayCarry(ref, target, strings.Contains(p.Pos[0], ":"), p.Bools["yes"])
	if !ok {
		return 1
	}
	m := e.Mover
	if m == nil {
		m = libMover{}
	}
	return m.Move(e, ref, target, yes, p.Bools["allow-org-change"])
}

// moveSource reads what to move. A bare id stands for the one other account that holds the session:
// a move keeps the original, so several can, and then the user has to say which.
func (e *Env) moveSource(s, target string) (ma.SessionRef, int) {
	if strings.Contains(s, ":") {
		ref, err := ma.ParseSessionRef(s)
		if err != nil {
			return ma.SessionRef{}, e.fail(err)
		}
		return ref, 0
	}
	_, locs, err := e.locate(s)
	if err != nil {
		return ma.SessionRef{}, e.fail(err)
	}
	var from []string
	unnamed := ""
	for _, l := range locs {
		if l.Account == "" {
			unnamed = e.shown("", l.ConfigDir)
		} else if l.Account != target && !slices.Contains(from, l.Account) {
			from = append(from, l.Account)
		}
	}
	switch {
	case len(from) == 1:
		return ma.SessionRef{Account: from[0], SessionID: s}, 0
	case len(from) > 1:
		e.errorf("session %s is in %s; say which one to move, for example %s:%s", s, strings.Join(from, " and "), from[0], s)
	case unnamed != "":
		e.errorf("session %s is in %s, an account without a name, so it cannot be moved", s, unnamed)
	case len(locs) > 0:
		e.errorf("session %s is already in %s, and in no other account", s, target)
	default:
		e.errorf("session %s not found in any account", s)
	}
	return ma.SessionRef{}, 1
}

// mayCarry looks for a newer copy of a session in an account without a name, which cannot be moved. The
// older one goes only when the user named its account or says so now, and then needs no second question.
func (e *Env) mayCarry(ref ma.SessionRef, target string, named, yes bool) (answered, ok bool) {
	s := ref.Account + ":" + ref.SessionID
	locs, err := ma.LocateSession(e.Inputs(), ref.SessionID)
	if err != nil {
		if !named {
			e.fail(err)
			return yes, false
		}
		e.errorf("warning: cannot look for a newer copy of %s: %v", s, err)
		return yes, true
	}
	newer, from := "", e.known(ref.Account)
	for _, l := range locs { // newest first
		if l.Account == from {
			break
		}
		if l.Account == "" && newer == "" {
			newer = l.ConfigDir
		}
	}
	if newer == "" {
		return yes, true
	}
	e.errorf("a newer copy of %s is in %s, an account without a name, so that one cannot be moved", s, e.tilde(newer))
	if named {
		return yes, true
	}
	if !yes && e.confirm("Go on with the older copy in "+ref.Account+"?", false) {
		return true, true
	}
	e.errorf("nothing was moved; `ccma resume %s` goes on with the newer copy, `ccma move %s %s` moves the older one", ref.SessionID, s, target)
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
		if !e.orgConsent(plan.CrossesOrg, target, "Its admins may be able to read the whole history once it continues there.",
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

// orgConsent asks before a conversation reaches another organization than it has been sent to. It
// is true without a question when it does not.
func (e *Env) orgConsent(crosses ma.Tri, target, consequence, question string, allowed bool) bool {
	if crosses == ma.TriFalse {
		return true
	}
	what := "belongs to another organization"
	if crosses == ma.TriUnknown {
		what = "may belong to another organization (it cannot be told)"
	}
	e.printf("%s %s than this conversation has been sent to.", target, what)
	e.printf("%s", consequence)
	return allowed || e.confirm(question, false)
}
