package cli

import (
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// cmdMove moves a session to another account (spec B8): plan, ask, hop, print the resume command.
func cmdMove(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"yes", "allow-org-change"}, nil)
	if err != nil || len(p.Pos) != 2 {
		e.errorf("usage: ccma move <account:id> <account> [--yes] [--allow-org-change]")
		return 2
	}
	ref, err := ma.ParseSessionRef(p.Pos[0])
	if err != nil {
		return e.fail(err)
	}
	m := e.Mover
	if m == nil {
		m = libMover{}
	}
	return m.Move(e, ref, p.Pos[1], p.Bools["yes"], p.Bools["allow-org-change"])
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
		what := "belongs to another organization"
		if plan.CrossesOrg == ma.TriUnknown {
			what = "may belong to another organization (it cannot be told)"
		}
		e.printf("%s %s than this conversation has been sent to.", target, what)
		e.printf("Its admins may be able to read the whole history once it continues there.")
		if !allowOrg && !e.confirm("Move it to "+target+" anyway?", false) {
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
