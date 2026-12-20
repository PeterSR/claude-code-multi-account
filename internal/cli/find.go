package cli

import (
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

func cmdFind(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 1 {
		e.errorf("usage: ccma find <session-id>")
		return 2
	}
	locs, err := ma.LocateSession(e.Inputs(), p.Pos[0])
	if err != nil {
		return e.fail(err)
	}
	if len(locs) == 0 {
		e.errorf("session %s not found in any account", p.Pos[0])
		return 1
	}
	for _, l := range locs {
		cwd := "?"
		if l.Cwd != nil {
			cwd = *l.Cwd
		}
		e.printf("%s:%s  %s  %s  cwd %s", l.Account, p.Pos[0], l.Mtime, l.Status, cwd)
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
