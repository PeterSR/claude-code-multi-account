package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"

	"github.com/PeterSR/claude-code-multi-account/internal/proc"
)

// A socket shim is an entry in the session registry for an agent that is not a Claude Code session,
// written by package shim of github.com/PeterSR/claude-code-socket-transport. It has nothing to do
// with `ccma shim`.

// socketShimMarker is the field, set to true, that such an entry carries.
const socketShimMarker = "ccsockShim"

var sessionFile = regexp.MustCompile(`^[1-9][0-9]{0,9}\.json$`)

type socketShim struct {
	pid       int
	procStart string
	// status is that of spec B3.
	status string
}

// socketShims lists the marked entries of an account.
func (e *Env) socketShims(name string) ([]socketShim, error) {
	h, err := e.home(name)
	if err != nil || h == nil {
		return nil, err
	}
	ls, err := ma.LiveSessions(e.Inputs(), name)
	if err != nil {
		return nil, err
	}
	var out []socketShim
	for _, s := range ls.Sessions {
		file := strconv.Itoa(s.PID) + ".json"
		path := filepath.Join(h.ConfigDir, "sessions", file)
		// reading a fifo would hang
		if fi, err := os.Stat(path); !sessionFile.MatchString(file) || err != nil || !fi.Mode().IsRegular() {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var rec map[string]any
		if json.Unmarshal(b, &rec) != nil || rec[socketShimMarker] != true {
			continue
		}
		start, _ := rec["procStart"].(string)
		out = append(out, socketShim{pid: s.PID, procStart: start, status: s.Status})
	}
	return out, nil
}

// verifiedSocketShims are the pids of the marked entries that do not follow the slot. A wrong answer
// would move a live session to another login, so the marker alone proves nothing: the process has to
// be the one that wrote the entry, and it has to be visibly something other than Claude Code.
func (e *Env) verifiedSocketShims(name string) ([]int, error) {
	shims, err := e.socketShims(name)
	if err != nil || len(shims) == 0 {
		return nil, err
	}
	procs, err := e.Procs.List()
	if err != nil {
		return nil, err
	}
	var out []int
	for _, s := range shims {
		info, found := e.LibProcs.Lookup(s.pid)
		if s.status != ma.SessionLive || found != ma.ProcFound || info.Start == nil || *info.Start != s.procStart {
			continue
		}
		i := slices.IndexFunc(procs, func(p proc.Proc) bool { return p.PID == s.pid })
		// without its arguments and program it could be a claude
		if i < 0 || len(procs[i].Argv) == 0 || procs[i].Exe == "" || proc.IsClaude(procs[i]) {
			continue
		}
		out = append(out, s.pid)
	}
	return out, nil
}

// runningSocketShims are the pids of the marked entries that are or may be running. They hold paths
// into the directory of the account, so it must not move under them.
func (e *Env) runningSocketShims(name string) ([]int, error) {
	shims, err := e.socketShims(name)
	var out []int
	for _, s := range shims {
		if s.status != ma.SessionDead {
			out = append(out, s.pid)
		}
	}
	return out, err
}

func pidList(pids []int) string {
	parts := make([]string, len(pids))
	for i, p := range pids {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ", ")
}
