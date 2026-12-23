package cli

import (
	"errors"
	"path/filepath"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// held is a session that was asked for by its id: the copy to go on with first, then those of other accounts.
type held struct {
	*ma.FoundSession
	id string
	// asked is true when the user named the account.
	asked bool
}

// copies are all accounts that have the session, the one to go on with first.
func (h *held) copies() []ma.SessionCopy {
	return append([]ma.SessionCopy{h.SessionCopy}, h.Others...)
}

// session finds a session in every account by its id, or in one account by <account>:<id>. It says what is
// wrong when it returns nil.
func (e *Env) session(s string) *held {
	account, id, asked := strings.Cut(s, ":")
	if !asked {
		id = s
	}
	f, err := ma.FindSession(e.Inputs(), s, ma.FindSessionOptions{})
	var known *ma.Error
	switch {
	case errors.As(err, &known) && known.Code == ma.CodeSessionNotFound:
		e.errorf("session %s not found in %s; ccma find %s looks in every account", id, account, id)
	case err != nil:
		e.fail(err)
	case f == nil:
		e.errorf("session %s not found in any account", id)
	default:
		return &held{f, id, asked}
	}
	return nil
}

// unseen says what keeps a newer copy from being seen, empty when nothing does. An account in front of the id
// settles which copy is meant.
func (e *Env) unseen(h *held) string {
	if h.asked || len(h.Unread) == 0 {
		return ""
	}
	return "there may be a newer copy of " + h.id + " that cannot be seen, because of " + e.tilde(h.Unread[0])
}

// mayMiss asks before a copy goes on while a newer one may be out of sight.
func (e *Env) mayMiss(h *held, c ma.SessionCopy) bool {
	why := e.unseen(h)
	if why == "" {
		return true
	}
	e.errorf("%s", why)
	if e.confirm("Go on with the copy in "+e.shown(c.Account.Name, c.Account.ConfigDir)+"?", false) {
		return true
	}
	e.errorf("nothing was started or moved")
	if c.Account.Name != "" {
		e.errorf("%s:%s in place of the id says that this copy is meant", c.Account.Name, h.id)
	}
	return false
}

func cmdFind(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 1 {
		e.errorf("usage: ccma find [account:]<session-id>")
		return 2
	}
	// every file with that id, also one that Claude Code would not resume, with what its transcript says
	id, in := p.Pos[0], []string(nil)
	if strings.Contains(id, ":") {
		ref, err := ma.ParseSessionRef(id)
		if err != nil {
			return e.fail(err)
		}
		id, in = ref.SessionID, []string{ref.Account}
	}
	locs, err := ma.LocateSession(e.Inputs(), id, in...)
	if err != nil {
		return e.fail(err)
	}
	if len(locs) == 0 {
		e.session(p.Pos[0]) // says why, and what could not be looked into
		return 1
	}
	for _, l := range locs {
		e.printf("%s:%s  %s  %s  cwd %s", e.shown(l.Account, l.ConfigDir), id, l.Mtime, l.Status, str(l.Cwd, "?"))
		line := "  " + l.TranscriptPath
		if len(l.OrgsSeen) > 0 {
			line += "  orgs seen: " + strings.Join(l.OrgsSeen, ", ")
		}
		e.printf("%s", line)
	}
	if f, err := ma.FindSession(e.Inputs(), p.Pos[0], ma.FindSessionOptions{NoLogins: true}); err != nil {
		e.errorf("warning: ccma resume cannot take it: %v", err)
	} else if f != nil {
		if why := e.unseen(&held{f, id, in != nil}); why != "" {
			e.errorf("warning: %s", why)
		}
	}
	return 0
}

func cmdSessions(e *Env, args []string) int {
	p, err := parseArgs(args, nil, []string{"cwd"})
	if err != nil || len(p.Pos) != 0 {
		e.errorf("usage: ccma sessions [--cwd DIR]")
		return 2
	}
	cwd := e.Cwd
	if v, ok := p.Strs["cwd"]; ok {
		cwd = v
		if !filepath.IsAbs(cwd) {
			cwd = filepath.Join(e.Cwd, cwd)
		}
	}
	rows, err := ma.SessionsForAll(e.Inputs(), cwd)
	if err != nil {
		return e.fail(err)
	}
	if len(rows) == 0 {
		e.printf("no sessions for %s", cwd)
		return 0
	}
	for _, r := range rows {
		e.printf("%s:%s  %s", e.shown(r.Account, r.ConfigDir), r.ID, r.Mtime)
	}
	return 0
}
