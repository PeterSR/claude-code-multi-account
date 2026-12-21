package cli

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"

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
	// ConfigDir is the CLAUDE_CONFIG_DIR it runs with, empty when unset. Unreadable says it is not known.
	ConfigDir  string
	Unreadable bool
	// Ancestor is true when the process is a parent (at any depth) of this process.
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
	// without case, since most file systems of macOS and Windows have none
	if strings.EqualFold(filepath.Clean(cfg), slot) {
		return Blocker, "CLAUDE_CONFIG_DIR is ~/.claude"
	}
	if ss, has := vars["CLAUDE_SECURESTORAGE_CONFIG_DIR"]; has && (ss == "" || strings.EqualFold(filepath.Clean(ss), slot)) {
		return Blocker, "CLAUDE_SECURESTORAGE_CONFIG_DIR is empty or ~/.claude"
	}
	return Pinned, ""
}

// ancestors walks the parent chain of this process up to pid 1. With a table that can read any
// process (proc.Parenter) it uses unfiltered stat reads and returns an error when the chain
// cannot be followed to pid 1. Other tables (fakes) use the listed processes and never fail.
func (e *Env) ancestors(all []proc.Proc) (map[int]bool, error) {
	anc := map[int]bool{}
	if pr, ok := e.Procs.(proc.Parenter); ok {
		pid := e.Pid
		for steps := 0; ; steps++ {
			if pid == 1 {
				return anc, nil
			}
			if steps >= 4096 {
				return anc, fmt.Errorf("parent chain of %d is too long", e.Pid)
			}
			pp, err := pr.Parent(pid)
			if err != nil {
				return anc, fmt.Errorf("cannot follow the parent chain of %d to pid 1: %w", e.Pid, err)
			}
			if pp <= 0 || anc[pp] {
				return anc, fmt.Errorf("parent chain of %d ends at %d, not at pid 1", e.Pid, pid)
			}
			anc[pp] = true
			pid = pp
		}
	}
	parent := map[int]int{}
	for _, p := range all {
		parent[p.PID] = p.PPID
	}
	for pid, steps := e.Pid, 0; steps < 4096; steps++ {
		pp, ok := parent[pid]
		if !ok || pp <= 0 || anc[pp] {
			break
		}
		anc[pp] = true
		pid = pp
	}
	return anc, nil
}

// checkAncestry returns an error when the ancestors of this process cannot all be examined; use
// and setup refuse then, since they could not tell whether they run inside a Claude Code session.
func (e *Env) checkAncestry() error {
	all, err := e.Procs.List()
	if err != nil {
		return err
	}
	_, err = e.ancestors(all)
	return err
}

// ScanClaude lists the Claude Code processes of the user, classified, with ancestors of this
// process marked. This process itself is never listed.
func (e *Env) ScanClaude() ([]CProc, error) {
	all, err := e.Procs.List()
	if err != nil {
		return nil, err
	}
	anc, _ := e.ancestors(all)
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
		cp := CProc{Proc: p, Class: c, Why: why, Ancestor: anc[p.PID], Unreadable: vars == nil}
		if d := vars[ma.EnvConfigDir]; d != "" {
			cp.ConfigDir = filepath.Clean(d)
		}
		out = append(out, cp)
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
