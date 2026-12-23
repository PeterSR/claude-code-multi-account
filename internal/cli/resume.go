package cli

import (
	"errors"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// newest finds the session s names, the newest copy when several accounts hold one, since a move keeps
// the original. target is the real name of the account named after it, empty when there is none.
func (e *Env) newest(s string, target string) (id string, loc *ma.SessionLocation, to string, code int) {
	var err error
	if target != "" {
		if to, err = e.account(target); err != nil {
			return "", nil, "", e.fail(err)
		}
	}
	id, locs, err := e.locate(s)
	if err != nil {
		return "", nil, "", e.fail(err)
	}
	if len(locs) == 0 {
		e.errorf("session %s not found", s)
		return "", nil, "", 1
	}
	return id, &locs[0], to, 0
}

// cmdResume resumes a session by id: where it is, or on another account after moving it there.
func cmdResume(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"yes", "allow-org-change"}, nil)
	if err != nil || len(p.Pos) < 1 || len(p.Pos) > 2 {
		e.errorf("usage: ccma resume [account:]<session-id> [account] [--yes] [--allow-org-change] [-- args]")
		return 2
	}
	if !e.Terminal {
		e.errorf("resume starts claude and needs a terminal; use ccma move to only move a session")
		return 1
	}
	id, loc, to, code := e.newest(p.Pos[0], strings.Join(p.Pos[1:], ""))
	if code != 0 {
		return code
	}
	at := e.shown(loc.Account, loc.ConfigDir)
	if to != "" && loc.Account == "" {
		e.errorf("session %s is in %s, an account without a name, so it cannot be moved; ccma resume %s resumes it there", id, at, id)
		return 1
	}
	c := &choice{}
	if loc.Account != "" {
		c = e.choiceFor(loc.Account)
	}
	if to != "" && to != loc.Account {
		if !e.mayLaunch(to) {
			return 1
		}
		// named: a bare id took the newest copy
		yes, ok := e.mayCarry(ma.SessionRef{Account: loc.Account, SessionID: id}, to, true, p.Bools["yes"])
		if !ok {
			return 1
		}
		res, code := e.moveSession(loc.Account+":"+id, to, "Continue "+loc.Account+":"+id+" as "+to+"?",
			yes, p.Bools["allow-org-change"])
		if code != 0 {
			return code
		}
		return e.supervise(*resumed(res, to, p.Rest, c))
	}
	if loc.Status == ma.SessionLive || loc.Status == ma.SessionUnknown {
		e.errorf("%s:%s is running, or may be; stop it first (ccma status lists it)", at, id)
		return 1
	}
	if loc.Account != "" && !e.mayLaunch(loc.Account) {
		return 1
	}
	e.errorf("running claude as %s (the session is there)", at)
	l := launch{account: loc.Account, configDir: loc.ConfigDir, args: append([]string{"--resume", id}, p.Rest...), dir: str(loc.Cwd, ""), from: c}
	return e.supervise(l)
}

// cmdPickup starts a new conversation in this directory that begins by reading the end of another
// session, wherever that is. The session is not moved or changed, so it may even be running.
func cmdPickup(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"allow-org-change"}, nil)
	if err != nil || len(p.Pos) < 1 || len(p.Pos) > 2 {
		e.errorf("usage: ccma pickup [account:]<session-id> [account] [--allow-org-change] [-- args]")
		return 2
	}
	if !e.Terminal {
		e.errorf("pickup starts claude and needs a terminal")
		return 1
	}
	id, loc, to, code := e.newest(p.Pos[0], strings.Join(p.Pos[1:], ""))
	if code != 0 {
		return code
	}
	var c *choice
	if to != "" {
		c = e.choiceFor(to)
	} else if c, err = e.chooseHere(p.Rest); err != nil {
		return e.fail(err)
	}
	if c.name == "" {
		e.errorf("CLAUDE_CONFIG_DIR is not an account; name the account to use")
		return 1
	}
	if !e.mayLaunch(c.name) {
		return 1
	}
	if c.name != loc.Account {
		crosses, err := e.crossesOrg(loc, id, c.name)
		if err != nil {
			return e.fail(err)
		}
		if !e.orgConsent(crosses, c.name, "Its admins may be able to read what claude reads of the history.",
			"Read it as "+c.name+" anyway?", p.Bools["allow-org-change"]) {
			e.errorf("not started; pass --allow-org-change to start without asking")
			return 1
		}
	}
	a, err := e.find(c.name)
	if err != nil {
		return e.fail(err)
	}
	e.announce(c, a.OverriddenBy, true)
	// the prompt comes first: a flag that takes several values would swallow it
	return e.supervise(launch{account: c.name, args: append([]string{pickupPrompt(loc)}, p.Rest...), from: c})
}

// crossesOrg says whether another account that reads a session is in another organization than it has
// been sent to. The library says it only for a session that can move, which reading does not need.
func (e *Env) crossesOrg(loc *ma.SessionLocation, id, to string) (ma.Tri, error) {
	if loc.Account == "" {
		return ma.TriUnknown, nil // no move is planned for an account without a name
	}
	plan, err := ma.PlanMove(e.Inputs(), loc.Account+":"+id, to) // changes nothing
	var known *ma.Error
	if errors.As(err, &known) && (known.Code == ma.CodeDestinationBlocked || known.Code == ma.CodeSourceBlocked) {
		return ma.TriUnknown, nil
	}
	if err != nil {
		return ma.TriUnknown, err
	}
	return plan.CrossesOrg, nil
}

func pickupPrompt(loc *ma.SessionLocation) string {
	s := "Pick up the work of an earlier Claude Code session. Its transcript is " + loc.TranscriptPath + "."
	if loc.Cwd != nil {
		s += " It worked in " + *loc.Cwd + "."
	}
	if loc.Status == ma.SessionLive {
		s += " It is still running, so do not change files it may be working on."
	}
	return s + " The file is JSON lines and can be large: read its last messages first, and go further back only for" +
		" what you need. Do not change the transcript. Then tell me in a few lines where it stopped and what you" +
		" would do next, and wait for my answer."
}
