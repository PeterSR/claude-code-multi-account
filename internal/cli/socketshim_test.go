package cli

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// addShim runs a process that is not Claude Code and writes a marked entry for it in the account.
func (f *fixture) addShim(account string, pid int) {
	f.t.Helper()
	f.table.procs = append(f.table.procs, procOf{PID: pid, PPID: 1, Argv: []string{"codex-shim"}, Exe: "/usr/bin/codex-shim"})
	f.entry(account, pid, `"procStart":"100"`)
	f.e.LibProcs.(libTable).live[pid] = "100"
}

func (f *fixture) entry(account string, pid int, fields string) {
	f.t.Helper()
	f.write(".claude-"+account+"/sessions/"+itoa(pid)+".json", `{"pid":`+itoa(pid)+`,"ccsockShim":true,`+fields+`}`)
}

func shimFixture(t *testing.T) *fixture {
	f := useFixture(t)
	f.e.LibProcs = libTable{live: map[int]string{}}
	return f
}

func (f *fixture) verified() []int {
	f.t.Helper()
	pids, err := f.e.verifiedSocketShims("work")
	must(f.t, err)
	return pids
}

func TestUseVerifiedShimDoesNotBlock(t *testing.T) {
	f := shimFixture(t)
	f.addShim("work", 400)
	f.ok("status")
	contains(t, f.out.String(), "blockers: none", "socket shims (do not block): 1 (400)", "1 live session(s)")
	f.ok("status", "--json")
	var doc statusDoc
	must(t, json.Unmarshal(f.out.Bytes(), &doc))
	if len(doc.SocketShims) != 1 || doc.SocketShims[0].PID != 400 || len(doc.Processes) != 0 {
		t.Errorf("%s", f.out)
	}
	f.ok("use", "personal")
	contains(t, f.out.String(), "socket shims (do not block): 1 (400)")
	if f.slotName() != "personal" || len(f.table.signals) != 0 {
		t.Errorf("slot %s, signals %v", f.slotName(), f.table.signals)
	}
}

func TestUseStopLeavesShims(t *testing.T) {
	f := shimFixture(t)
	f.addShim("work", 400)
	f.table.add(300, 1, "claude", map[string]string{})
	f.ok("use", "personal", "--stop")
	if got := strings.Join(f.table.signals, ","); got != "terminated:300" {
		t.Errorf("signals %s", got)
	}
}

func TestShimNotVerified(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(f *fixture)
		// blocks: the library takes the entry for a live or possibly live session
		blocks bool
	}{
		{"wrong start token", func(f *fixture) { f.entry("work", 400, `"procStart":"99"`) }, false},
		{"dead pid", func(f *fixture) { delete(f.e.LibProcs.(libTable).live, 400); f.table.procs = nil }, false},
		{"no start token", func(f *fixture) { f.entry("work", 400, `"name":"x"`) }, true},
		{"only a Windows start token", func(f *fixture) { f.entry("work", 400, `"procStartFt":"100"`) }, false},
		{"another pid domain", func(f *fixture) { f.entry("work", 400, `"procStart":"100","pidDomain":"other"`) }, true},
		{"process not listed", func(f *fixture) { f.table.procs = nil }, true},
		{"program unreadable", func(f *fixture) { f.table.procs[0].Exe = "" }, true},
		{"claude by name", func(f *fixture) { f.table.procs[0].Argv = []string{"claude"} }, true},
		{"claude by program", func(f *fixture) { f.table.procs[0].Exe = "/h/.local/share/claude/versions/2.0.0" }, true},
		{"marker not true", func(f *fixture) {
			f.write(".claude-work/sessions/400.json", `{"pid":400,"ccsockShim":"true","procStart":"100"}`)
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := shimFixture(t)
			f.addShim("work", 400)
			c.change(f)
			if got := f.verified(); len(got) != 0 {
				t.Fatalf("verified %v", got)
			}
			code, slot := f.run("use", "personal"), f.slotName()
			if c.blocks && (code != 1 || slot != "work") || !c.blocks && (code != 0 || slot != "personal") {
				t.Errorf("code %d, slot %s: %s%s", code, slot, f.out, f.errb)
			}
			if strings.Contains(f.out.String(), "socket shims") {
				t.Errorf("reported as a shim: %s", f.out)
			}
		})
	}
}

func TestUseMarkedClaudeStillBlocks(t *testing.T) {
	f := shimFixture(t)
	f.table.add(300, 1, "claude", map[string]string{})
	f.table.procs[0].Exe = "/usr/bin/claude"
	f.entry("work", 300, `"procStart":"100"`)
	f.e.LibProcs.(libTable).live[300] = "100"
	f.refused([]string{"use", "personal"}, "pid 300", "--stop")
	if got := f.verified(); slices.Contains(got, 300) {
		t.Errorf("verified %v", got)
	}
}

func TestShimBlocksMoveHome(t *testing.T) {
	f := shimFixture(t)
	f.addShim("personal", 400)
	f.refused([]string{"move-home", "personal", "--yes"}, "socket shims", "pid 400")
	if f.dir("personal") != filepath.Join(f.home, ".claude-personal") {
		t.Fatal("moved")
	}
	delete(f.e.LibProcs.(libTable).live, 400)
	f.ok("move-home", "personal", "--yes")
}

func TestShimBlocksSetup(t *testing.T) {
	f := setupFixture(t)
	f.e.LibProcs = libTable{live: map[int]string{400: "100"}}
	f.table.procs = append(f.table.procs, procOf{PID: 400, PPID: 1, Argv: []string{"codex-shim"}, Exe: "/usr/bin/codex-shim"})
	f.write(".claude/sessions/400.json", `{"pid":400,"ccsockShim":true,"procStart":"100"}`)
	f.refused([]string{"setup", "work", "--yes"}, "SESSION_LIVE", "400")
}
