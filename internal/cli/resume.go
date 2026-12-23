package cli

import (
	"fmt"
	"os"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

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
	to, h := "", (*held)(nil)
	if len(p.Pos) == 2 {
		if to, err = e.account(p.Pos[1]); err != nil {
			return e.fail(err)
		}
	}
	if h = e.session(p.Pos[0]); h == nil {
		return 1
	}
	id, from := h.id, h.Account.Name
	at := e.shown(from, h.Account.ConfigDir)
	if to != "" && from == "" {
		e.errorf("session %s is in %s, an account without a name, so it cannot be moved; ccma resume %s resumes it there", id, at, id)
		return 1
	}
	if !e.mayMiss(h, h.SessionCopy) {
		return 1
	}
	c := &choice{}
	if from != "" {
		c = e.choiceFor(from)
	}
	if to != "" && to != from {
		if !e.mayLaunch(to) {
			return 1
		}
		yes, ok := e.mayCarry(h, h.SessionCopy, to, true, p.Bools["yes"]) // named: a bare id took the newest copy
		if !ok {
			return 1
		}
		res, code := e.moveSession(from+":"+id, to, "Continue "+from+":"+id+" as "+to+"?",
			yes, p.Bools["allow-org-change"])
		if code != 0 {
			return code
		}
		return e.supervise(*resumed(res, to, p.Rest, c))
	}
	if h.Status == ma.SessionLive || h.Status == ma.SessionUnknown {
		for _, o := range h.Others { // the one that runs can be in another account, after a switch
			if o.Session.Status == h.Status && h.Session.Status != h.Status {
				at = e.shown(o.Account.Name, o.Account.ConfigDir)
			}
		}
		e.errorf("%s:%s is running, or may be; stop it first (ccma status lists it)", at, id)
		return 1
	}
	dir, err := e.resumeDir(h)
	if err != nil {
		return e.fail(err)
	}
	args, ok := e.resumeArgs(h, p.Bools["allow-org-change"])
	if !ok {
		return 1
	}
	if from != "" && !e.mayLaunch(from) {
		return 1
	}
	e.errorf("running claude as %s (the session is there)", at)
	return e.supervise(launch{account: from, configDir: h.Account.ConfigDir, args: append(args, p.Rest...), dir: dir, from: c})
}

// resumeDir is where claude finds the session.
func (e *Env) resumeDir(h *held) (string, error) {
	if h.Session.Cwd == nil {
		if ma.ProjectSlug(e.Cwd) == h.Session.Slug {
			return e.Cwd, nil // its transcript does not say, but this is the project it is filed under
		}
		return "", fmt.Errorf("the transcript does not say which directory session %s belongs to; go there and run this again: %s", h.id, h.Session.TranscriptPath)
	}
	if fi, err := os.Stat(*h.Session.Cwd); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("session %s belongs to %s, which is not there, and claude finds it only from there; ccma pickup %s starts a new conversation from it", h.id, *h.Session.Cwd, h.id)
	}
	return *h.Session.Cwd, nil
}

// resumeArgs are the arguments that resume a session on its own account. Claude Code refuses one that another
// login had last, as after a move, unless it is told that this is meant.
func (e *Env) resumeArgs(h *held, allowOrg bool) (args []string, ok bool) {
	args = []string{"--resume", h.id}
	locs, err := ma.LocateSessionWith(e.Inputs(), h.id, ma.LocateOptions{Accounts: []ma.AccountPlace{h.Account}})
	if err != nil || len(locs) == 0 || locs[0].Owner == nil || h.Account.Login == nil {
		return args, true
	}
	owner, login := locs[0].Owner, h.Account.Login
	if owner.AccountUUID == nil || owner.OrganizationUUID == nil || *owner.AccountUUID == login.AccountUUID && *owner.OrganizationUUID == login.OrganizationUUID {
		return args, true
	}
	at := e.shown(h.Account.Name, h.Account.ConfigDir)
	orgs, err := ma.OrganizationsFor(e.Inputs(), h.Session, h.Account)
	if err != nil {
		e.fail(err)
		return nil, false
	}
	if !e.orgConsent(orgs, at, "Its admins may be able to read the whole history once it continues there.", "Resume it as "+at+" anyway?", allowOrg) {
		e.errorf("not started; pass --allow-org-change to start without asking")
		return nil, false
	}
	return append(args, "--allow-account-switch"), true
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
	var c *choice
	if len(p.Pos) == 2 {
		to, err := e.account(p.Pos[1])
		if err != nil {
			return e.fail(err)
		}
		c = e.choiceFor(to)
	}
	h := e.session(p.Pos[0])
	if h == nil {
		return 1
	}
	if c == nil {
		if c, err = e.chooseHere(p.Rest); err != nil {
			return e.fail(err)
		}
	}
	if c.name == "" {
		e.errorf("CLAUDE_CONFIG_DIR is not an account; name the account to use")
		return 1
	}
	if !e.mayLaunch(c.name) {
		return 1
	}
	a, err := e.find(c.name)
	if err != nil {
		return e.fail(err)
	}
	if c.name != h.Account.Name {
		orgs, err := ma.OrganizationsFor(e.Inputs(), h.Session, a)
		if err != nil {
			return e.fail(err)
		}
		if !e.orgConsent(orgs, c.name, "Its admins may be able to read what claude reads of the history.",
			"Read it as "+c.name+" anyway?", p.Bools["allow-org-change"]) {
			e.errorf("not started; pass --allow-org-change to start without asking")
			return 1
		}
	}
	if why := e.unseen(h); why != "" {
		e.errorf("warning: %s", why)
	}
	e.announce(c, a.OverriddenBy, true)
	// the prompt comes first: a flag that takes several values would swallow it
	return e.supervise(launch{account: c.name, args: append([]string{pickupPrompt(h)}, p.Rest...), from: c})
}

func pickupPrompt(h *held) string {
	s := "Pick up the work of an earlier Claude Code session. Its transcript is " + h.Session.TranscriptPath + "."
	if h.Session.Cwd != nil {
		s += " It worked in " + *h.Session.Cwd + "."
	}
	if h.Status == ma.SessionLive {
		s += " It is still running, so do not change files it may be working on."
	}
	return s + " The file is JSON lines and can be large: read its last messages first, and go further back only for" +
		" what you need. Do not change the transcript. Then tell me in a few lines where it stopped and what you" +
		" would do next, and wait for my answer."
}
