package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// held is a session that was asked for by its id: the copy to go on with first, then those of other accounts.
type held struct {
	*ma.FoundSession
	// asked is true when the user named the account.
	asked bool
	// byFlag is true for a command that takes the account as --from, not in front of an id.
	byFlag bool
}

// copies are all accounts that have the session, the one to go on with first.
func (h *held) copies() []ma.SessionCopy {
	return append([]ma.SessionCopy{h.SessionCopy}, h.Others...)
}

// session finds a session in every account by its id, or in one account by <account>:<id>. It says what is
// wrong when it returns nil.
func (e *Env) session(s string) *held {
	f, err := ma.FindSession(e.Inputs(), s, ma.FindSessionOptions{})
	var known *ma.Error
	switch {
	case errors.As(err, &known) && known.Code == ma.CodeSessionNotFound:
		account, id, _ := strings.Cut(s, ":")
		e.errorf("session %s not found in %s; ccma find %s looks in every account", id, account, id)
	case err != nil:
		e.fail(err)
	case f == nil:
		e.errorf("session %s not found in any account", s)
	default:
		return &held{FoundSession: f, asked: strings.Contains(s, ":")}
	}
	return nil
}

// unseen says what keeps a newer copy from being seen, empty when nothing does. An account in front of the id
// settles which copy is meant.
func (e *Env) unseen(h *held) string {
	if h.asked || len(h.Unread) == 0 {
		return ""
	}
	why := make([]string, len(h.Unread))
	for i, u := range h.Unread {
		why[i] = e.tilde(u.Path) + " cannot be read"
		if u.Code == ma.CodeConfigDirRedirected {
			why[i] = e.tilde(u.Path) + " sends the sessions of its account elsewhere"
		}
	}
	return "there may be a newer copy of " + h.ID + " that cannot be seen: " + strings.Join(why, ", ")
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
	switch {
	case c.Account.Name == "":
	case h.byFlag:
		e.errorf("--from %s says that this copy is meant", c.Account.Name)
	default:
		e.errorf("%s:%s in place of the id says that this copy is meant", c.Account.Name, h.ID)
	}
	return false
}

// running refuses a session that runs, or may run, in any account that has it: after a switch of ~/.claude that can be
// another one than the one with the newest copy. target is the account it is about to be moved to, empty when it stays.
func (e *Env) running(h *held, target string) bool {
	at, checked := h.SessionCopy, false
	for _, c := range h.copies() {
		if !checked && c.Session.Status == h.Status {
			at, checked = c, true
		}
	}
	session := e.shown(at.Account.Name, at.Account.ConfigDir) + ":" + h.ID
	if h.Status != ma.SessionUnknown || checked {
		return e.busy(session, h.Status)
	}
	// no process that cannot be checked: records that cannot be read are all that is uncertain
	var dirs, moved []string
	for _, c := range h.copies() {
		dirs = append(dirs, c.Account.ConfigDir)
	}
	if target != "" {
		a, err := e.find(target)
		if err != nil {
			e.fail(err)
			return true
		}
		dirs, moved = append(dirs, a.ConfigDir), []string{a.ConfigDir}
		if h.Account.Name != "" { // it is moved from there, or to there
			moved = append(moved, h.Account.ConfigDir)
		}
	}
	return !e.mayRun(h.ID, dirs, moved)
}

// mayRun asks before a session goes on although records in these config directories cannot be read, so that it may be
// running. --yes does not answer that. The files of the moved ones are about to change, which the library does not do
// where the records cannot even be listed.
func (e *Env) mayRun(id string, dirs, moved []string) bool {
	var paths, ask []string
	for _, d := range append(slices.Clone(dirs), moved...) {
		for _, p := range unreadRecords(d) {
			if !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
	}
	if len(paths) == 0 { // something else could not be read: say where the records are
		for _, d := range dirs {
			paths = append(paths, filepath.Join(d, "sessions"))
		}
	}
	for _, d := range moved {
		if p := filepath.Join(d, "sessions"); slices.Contains(unreadRecords(d), p) {
			e.errorf("it cannot be told whether session %s is running, since %s cannot be listed", id, e.tilde(p))
			e.errorf("nothing was moved: make it readable and run this again")
			return false
		}
	}
	for _, p := range paths {
		if !e.agreed[id+" "+p] {
			ask = append(ask, e.tilde(p))
		}
	}
	if len(ask) == 0 {
		return true
	}
	e.errorf("it cannot be told whether session %s is running, since this cannot be read: %s", id, strings.Join(ask, ", "))
	e.errorf("Claude Code records each running claude there, by its process id. Make it readable, or remove a record that no running claude wrote.")
	if e.confirm("Go on as if "+id+" is not running?", false) {
		if e.agreed == nil {
			e.agreed = map[string]bool{}
		}
		for _, p := range paths {
			e.agreed[id+" "+p] = true
		}
		return true
	}
	if !e.Interactive {
		e.errorf("run this in a terminal to be asked whether to go on")
	}
	e.errorf("nothing was started or moved")
	return false
}

// recordName is the name of a file in which Claude Code records a running process.
var recordName = regexp.MustCompile(`^[1-9][0-9]{0,9}\.json$`)

// unreadRecords are the session records of a config directory that are there and cannot be read, or the directory
// of the records when it cannot be listed. The library says that there are such, but not which.
func unreadRecords(configDir string) []string {
	absent := func(err error) bool { return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) }
	dir := filepath.Join(configDir, "sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if absent(err) {
			return nil
		}
		return []string{dir}
	}
	var out []string
	for _, entry := range entries {
		if !recordName.MatchString(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		fi, err := os.Stat(path)
		if err == nil && !fi.Mode().IsRegular() {
			continue
		}
		if err == nil {
			_, err = os.ReadFile(path)
		}
		if err != nil && !absent(err) {
			out = append(out, path)
		}
	}
	return out
}

// recorded is the status that the records of an account which can be read give a session.
func (e *Env) recorded(a *ma.DetectedAccount, id string) (string, error) {
	r, err := ma.LiveSessionsFor(e.Inputs(), a)
	if err != nil {
		return "", err
	}
	status := ma.SessionNone
	for _, s := range r.Sessions {
		if s.SessionID == nil || *s.SessionID != id || s.Status == ma.SessionDead {
			continue
		}
		if status = s.Status; status == ma.SessionLive {
			break
		}
	}
	return status, nil
}

// busy refuses a session by its status in one account.
func (e *Env) busy(session, status string) bool {
	switch status {
	case ma.SessionLive:
		e.errorf("%s is running; stop it first (ccma status lists it)", session)
	case ma.SessionUnknown:
		e.errorf("%s may be running (its process cannot be checked); stop it first", session)
	default:
		return false
	}
	return true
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
		if why := e.unseen(&held{FoundSession: f, asked: in != nil}); why != "" {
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
