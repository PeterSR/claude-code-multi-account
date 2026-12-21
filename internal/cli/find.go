package cli

import (
	"slices"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// locate finds a session in every account by its id, or in one account by <account>:<id>.
func (e *Env) locate(s string) (id string, locs []ma.SessionLocation, err error) {
	in := e.Inputs()
	if !strings.Contains(s, ":") {
		locs, err = ma.LocateSession(in, s)
		return s, locs, err
	}
	ref, err := ma.ParseSessionRef(s)
	if err != nil {
		return "", nil, err
	}
	// entries carry the real name of an account, also when default is a link to it
	accounts, err := ma.SelectAccounts(in, []string{ref.Account})
	if err != nil {
		return "", nil, err
	}
	all, err := ma.LocateSession(in, ref.SessionID)
	for _, l := range all {
		if slices.ContainsFunc(accounts, func(a ma.AccountDir) bool { return a.Name == l.Account }) {
			locs = append(locs, l)
		}
	}
	return ref.SessionID, locs, err
}

func cmdFind(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 1 {
		e.errorf("usage: ccma find [account:]<session-id>")
		return 2
	}
	id, locs, err := e.locate(p.Pos[0])
	if err != nil {
		return e.fail(err)
	}
	if len(locs) == 0 {
		if account, _, ok := strings.Cut(p.Pos[0], ":"); ok {
			e.errorf("session %s not found in %s; ccma find %s looks in every account", id, account, id)
		} else {
			e.errorf("session %s not found in any account", id)
		}
		return 1
	}
	for _, l := range locs {
		cwd := "?"
		if l.Cwd != nil {
			cwd = *l.Cwd
		}
		e.printf("%s:%s  %s  %s  cwd %s", l.Account, id, l.Mtime, l.Status, cwd)
		line := "  " + l.TranscriptPath
		if len(l.OrgsSeen) > 0 {
			line += "  orgs seen: " + strings.Join(l.OrgsSeen, ", ")
		}
		e.printf("%s", line)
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
		e.printf("%s:%s  %s", r.Account, r.ID, r.Mtime)
	}
	return 0
}
