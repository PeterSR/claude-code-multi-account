package cli

import (
	"path/filepath"
	"sort"

	"github.com/PeterSR/claude-code-multi-account/internal/proc"
)

// Class says whether a Claude Code process follows the slot.
type Class int

// Classes.
const (
	// Blocker follows the slot: it reads the hard-coded ~/.claude path.
	Blocker Class = iota
	// Pinned runs with CLAUDE_CONFIG_DIR set to an account directory.
	Pinned
)

func (c Class) String() string {
	if c == Blocker {
		return "blocker"
	}
	return "pinned"
}

// CProc is a classified Claude Code process.
type CProc struct {
	proc.Proc
	Class Class
	// Why explains a Blocker.
	Why string
	// Ancestor is true when the process is a parent (at any depth) of this ccma process.
	Ancestor bool
}

// classify decides blocker or pinned from a process environment (nil means unreadable).
func classify(home string, vars map[string]string) (Class, string) {
	if vars == nil {
		return Blocker, "environment unreadable"
	}
	slot := filepath.Join(home, ".claude")
	cfg, has := vars["CLAUDE_CONFIG_DIR"]
	if !has {
		return Blocker, "CLAUDE_CONFIG_DIR unset"
	}
	if cfg == "" {
		return Blocker, "CLAUDE_CONFIG_DIR empty"
	}
	if filepath.Clean(cfg) == slot {
		return Blocker, "CLAUDE_CONFIG_DIR is ~/.claude"
	}
	if ss, has := vars["CLAUDE_SECURESTORAGE_CONFIG_DIR"]; has && (ss == "" || filepath.Clean(ss) == slot) {
		return Blocker, "CLAUDE_SECURESTORAGE_CONFIG_DIR is empty or ~/.claude"
	}
	return Pinned, ""
}

// ScanClaude lists the Claude Code processes of the user, classified, with ancestors of this
// process marked. This process itself is never listed.
func (e *Env) ScanClaude() ([]CProc, error) {
	all, err := e.Procs.List()
	if err != nil {
		return nil, err
	}
	parent := map[int]int{}
	for _, p := range all {
		parent[p.PID] = p.PPID
	}
	anc := map[int]bool{}
	for pid, steps := e.Pid, 0; steps < 4096; steps++ {
		pp, ok := parent[pid]
		if !ok || pp <= 0 || anc[pp] {
			break
		}
		anc[pp] = true
		pid = pp
	}
	var out []CProc
	for _, p := range all {
		if p.PID == e.Pid || !proc.IsClaude(p) {
			continue
		}
		vars, err := e.Procs.Environ(p.PID)
		if err != nil {
			vars = nil
		}
		c, why := classify(e.Home, vars)
		out = append(out, CProc{Proc: p, Class: c, Why: why, Ancestor: anc[p.PID]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out, nil
}

func blockers(ps []CProc) []CProc {
	var out []CProc
	for _, p := range ps {
		if p.Class == Blocker {
			out = append(out, p)
		}
	}
	return out
}

func pinnedPids(ps []CProc) []int {
	var out []int
	for _, p := range ps {
		if p.Class == Pinned {
			out = append(out, p.PID)
		}
	}
	return out
}

func ancestorBlockers(ps []CProc) []CProc {
	var out []CProc
	for _, p := range blockers(ps) {
		if p.Ancestor {
			out = append(out, p)
		}
	}
	return out
}
