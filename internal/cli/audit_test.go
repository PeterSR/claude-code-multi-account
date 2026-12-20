package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PeterSR/claude-code-multi-account/internal/proc"
)

func TestRewriteAnywhereInStrings(t *testing.T) {
	in := `{"hooks":{"a":"bash -c 'cd /h/.claude/hooks && /h/.claude/x.sh /h/.claude/y'"},
"other":"/h/.claude-other/z /h/.claude","mnt":"/mnt/h/.claude/q","k/h/.claude/":"v",
"tilde":"~/.claude/a","env":"$HOME/.claude/b and /h/.claude/c","brace":"${HOME}/.claude/d"}`
	out, n, manual, err := rewriteJSONPrefix([]byte(in), "/h/.claude/", "/h/.claude-w/")
	must(t, err)
	want := `{"hooks":{"a":"bash -c 'cd /h/.claude-w/hooks && /h/.claude-w/x.sh /h/.claude-w/y'"},
"other":"/h/.claude-other/z /h/.claude","mnt":"/mnt/h/.claude/q","k/h/.claude/":"v",
"tilde":"~/.claude/a","env":"$HOME/.claude/b and /h/.claude-w/c","brace":"${HOME}/.claude/d"}`
	if string(out) != want || n != 2 {
		t.Fatalf("n=%d\n%s", n, out)
	}
	if len(manual) != 3 {
		t.Fatalf("manual %v", manual)
	}
}

func TestSetupRewritesHookCommandsAndListsManual(t *testing.T) {
	f := setupFixture(t)
	h := f.home
	f.write(".claude/settings.json", `{"statusLine":{"type":"command","command":"sh -c '`+h+`/.claude/sl.sh --x'"},
"hooks":{"Stop":[{"hooks":[{"command":"echo ~/.claude/a; `+h+`/.claude/b"}]}]}}`)
	if code := f.run("setup", "main", "--yes"); code != 0 {
		t.Fatalf("code %d %s", code, f.errb)
	}
	b, _ := os.ReadFile(h + "/.claude-main/settings.json")
	contains(t, string(b), h+"/.claude-main/sl.sh --x", "; "+h+"/.claude-main/b", "~/.claude/a")
	contains(t, f.out.String(), "manual edit", "settings.json: echo ~/.claude/a")
}

func TestSetupDoesNotWriteThroughSymlink(t *testing.T) {
	f := setupFixture(t)
	h := f.home
	real := f.write("dotfiles/settings.json", `{"x":"`+h+`/.claude/hooks/a.sh"}`)
	must(t, os.Remove(h+"/.claude/settings.json"))
	must(t, os.Symlink(real, h+"/.claude/settings.json"))
	if code := f.run("setup", "main", "--yes"); code != 0 {
		t.Fatalf("code %d %s", code, f.errb)
	}
	b, _ := os.ReadFile(real)
	if !strings.Contains(string(b), h+"/.claude/hooks/a.sh") {
		t.Fatalf("written through the link: %s", b)
	}
	fi, _ := os.Lstat(h + "/.claude-main/settings.json")
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("link replaced")
	}
	contains(t, f.errb.String(), "symbolic link", "settings.json")
}

func TestSetupUndoTextAndBackupReuse(t *testing.T) {
	f := setupFixture(t)
	h := f.home
	// an earlier attempt left a backup folder
	must(t, os.MkdirAll(h+"/.claude/.ccma-backup-20200101T000000Z", 0o700))
	if code := f.run("setup", "main", "--yes"); code != 0 {
		t.Fatalf("code %d %s", code, f.errb)
	}
	bk, _ := filepath.Glob(h + "/.claude-main/.ccma-backup-*")
	if len(bk) != 1 || !strings.HasSuffix(bk[0], "20200101T000000Z") {
		t.Fatalf("backups %v", bk)
	}
	if _, err := os.Stat(bk[0] + "/settings.json"); err != nil {
		t.Fatal(err)
	}
	contains(t, f.out.String(), h+"/.claude-main/.ccma-backup-20200101T000000Z", "~/.claude/.ccma-backup-20200101T000000Z", "repointed links")
}

func TestExecLoopWithWrapperByAbsolutePath(t *testing.T) {
	f := newFixture(t)
	f.account("work", "w@example.com")
	f.managed("work")
	wrapDir := filepath.Join(f.home, "wrap")
	realDir := filepath.Join(f.home, "real")
	must(t, os.MkdirAll(wrapDir, 0o755))
	must(t, os.MkdirAll(realDir, 0o755))
	must(t, os.WriteFile(filepath.Join(wrapDir, "claude"), []byte("#!/bin/sh\nexec \""+f.e.Executable+"\" exec -- \"$@\"\n"), 0o755))
	real := filepath.Join(realDir, "claude")
	must(t, os.WriteFile(real, []byte("\x7fELFreal"), 0o755))
	f.e.Vars["PATH"] = wrapDir + ":" + realDir
	f.run("exec") // the fake Exec returns, so the code is 127 by design
	if len(f.execd) != 1 || f.execd[0].path != real {
		t.Fatalf("execd %+v", f.execd)
	}
	if envMap(f.execd[0].env)["CCMA_EXEC"] != "1" {
		t.Fatal("CCMA_EXEC not set for the child")
	}
	// only the wrapper: no loop
	f.e.Vars["PATH"] = wrapDir
	f.execd = nil
	if code := f.run("exec"); code != 127 || len(f.execd) != 0 {
		t.Fatalf("code %d", code)
	}
}

func TestExecStrictWhenCcmaExecSet(t *testing.T) {
	f := newFixture(t)
	wrapDir := filepath.Join(f.home, "wrap")
	realDir := filepath.Join(f.home, "real")
	must(t, os.MkdirAll(wrapDir, 0o755))
	must(t, os.MkdirAll(realDir, 0o755))
	// a wrapper the plain detection would miss: the command is built from pieces
	must(t, os.WriteFile(filepath.Join(wrapDir, "claude"), []byte("#!/bin/sh\nC=ccma; X=exec\n$C $X -- \"$@\"\n"), 0o755))
	// an unrelated text script is not a real binary either
	other := filepath.Join(f.home, "other")
	must(t, os.MkdirAll(other, 0o755))
	must(t, os.WriteFile(filepath.Join(other, "claude"), []byte("#!/bin/sh\necho hi\n"), 0o755))
	node := filepath.Join(f.home, "node")
	must(t, os.MkdirAll(node, 0o755))
	must(t, os.WriteFile(filepath.Join(node, "claude"), []byte("#!/usr/bin/env node\nconsole.log(1)\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(realDir, "claude"), []byte("\x7fELFreal"), 0o755))
	f.e.Vars["CCMA_EXEC"] = "1"
	f.e.Vars["PATH"] = wrapDir + ":" + other + ":" + realDir
	f.run("exec")
	if len(f.execd) != 1 || f.execd[0].path != filepath.Join(realDir, "claude") {
		t.Fatalf("%+v", f.execd)
	}
	f.e.Vars["PATH"] = wrapDir + ":" + other + ":" + node
	f.execd = nil
	f.run("exec")
	if len(f.execd) != 1 || f.execd[0].path != filepath.Join(node, "claude") {
		t.Fatalf("node script: %+v", f.execd)
	}
	f.e.Vars["PATH"] = wrapDir + ":" + other
	f.execd = nil
	if code := f.run("exec"); code != 127 || len(f.execd) != 0 {
		t.Fatalf("code %d", code)
	}
	contains(t, f.errb.String(), "CCMA_EXEC=1")
}

func TestWrapperDetectionReadsPast1KiB(t *testing.T) {
	f := newFixture(t)
	d := filepath.Join(f.home, "w")
	must(t, os.MkdirAll(d, 0o755))
	body := "#!/bin/sh\n" + strings.Repeat("# padding\n", 300) + "exec ccma exec -- \"$@\"\n"
	must(t, os.WriteFile(filepath.Join(d, "claude"), []byte(body), 0o755))
	f.e.Vars["PATH"] = d
	if _, err := f.e.findClaude(); err == nil {
		t.Fatal("wrapper with the call late in the file not recognised")
	}
}

// parentTable is a fake table whose parent lookups can fail.
type parentTable struct {
	*fakeTable
	parents map[int]int
}

func (p parentTable) Parent(pid int) (int, error) {
	if pp, ok := p.parents[pid]; ok {
		return pp, nil
	}
	return 0, os.ErrPermission
}

func TestUseAndSetupRefuseWhenChainBroken(t *testing.T) {
	f := useFixture(t)
	f.e.Procs = parentTable{f.table, map[int]int{5000: 200}} // 200 unreadable
	if code := f.run("use", "personal"); code != 1 {
		t.Fatalf("use code %d", code)
	}
	contains(t, f.errb.String(), "parent chain")
	if f.slotName() != "work" {
		t.Fatal("slot changed")
	}
	g := setupFixture(t)
	g.e.Procs = parentTable{g.table, map[int]int{5000: 200}}
	if code := g.run("setup", "main", "--yes"); code != 1 {
		t.Fatalf("setup code %d", code)
	}
	if g.slotName() != "(unmanaged)" {
		t.Fatal("setup went ahead")
	}
	// a complete chain works
	f.e.Procs = parentTable{f.table, map[int]int{5000: 200, 200: 100, 100: 1}}
	if code := f.run("use", "personal"); code != 0 {
		t.Fatalf("use code %d %s", code, f.errb)
	}
}

func TestLinuxChainFixture(t *testing.T) {
	root := t.TempDir()
	mk := func(pid, stat string) {
		must(t, os.MkdirAll(filepath.Join(root, pid), 0o755))
		must(t, os.WriteFile(filepath.Join(root, pid, "stat"), []byte(stat), 0o644))
		must(t, os.WriteFile(filepath.Join(root, pid, "cmdline"), []byte("x\x00"), 0o644))
	}
	mk("1", "1 (init) S 0 1 1 0")
	mk("100", "100 (claude) S 1 1 1 0")
	mk("200", "200 (bash) S 100 1 1 0")
	mk("5000", "5000 (ccma) S 200 1 1 0")
	f := useFixture(t)
	f.e.Procs = &proc.Linux{Root: root, UID: -1}
	f.e.Pid = 5000
	must(t, os.WriteFile(filepath.Join(root, "100", "cmdline"), []byte("claude\x00"), 0o644))
	must(t, os.WriteFile(filepath.Join(root, "100", "environ"), []byte("A=1\x00"), 0o644))
	ps, err := f.e.ScanClaude()
	must(t, err)
	if len(ps) != 1 || !ps[0].Ancestor {
		t.Fatalf("%+v", ps)
	}
	if code := f.run("use", "personal"); code != 1 {
		t.Fatalf("ancestor blocker: code %d", code)
	}
	// break the chain: 200's stat disappears
	must(t, os.Remove(filepath.Join(root, "200", "stat")))
	if err := f.e.checkAncestry(); err == nil {
		t.Fatal("broken chain not detected")
	}
}

func TestStatuslineSkipsIdenticalEntryAndCleansUp(t *testing.T) {
	f := limitsFixture(t)
	payload := limitedPayload("s1", 100, 3600)
	f.e.Stdin = strings.NewReader(payload)
	f.run("limits", "statusline")
	first := limitsOf(t, f, "personal")
	if len(first) != 1 {
		t.Fatalf("%+v", first)
	}
	f.clock.t = f.clock.t.Add(time.Minute)
	f.e.Stdin = strings.NewReader(payload)
	f.run("limits", "statusline")
	second := limitsOf(t, f, "personal")
	if len(second) != 1 || *second[0].UpdatedAt != *first[0].UpdatedAt {
		t.Fatalf("rewritten: %+v vs %+v", second, first)
	}
	// stale files
	dir := filepath.Join(f.home, "state/claude-code-multi-account/statusline")
	old := f.clock.t.Add(-8 * 24 * time.Hour)
	recent := f.clock.t.Add(-time.Hour)
	for name, mt := range map[string]time.Time{"oldpayload.json": old, "recent.json": recent, ".s.json.ccma-tmp-1": f.clock.t.Add(-time.Hour), ".s.json.ccma-tmp-2": f.clock.t.Add(-time.Minute)} {
		p := filepath.Join(dir, name)
		must(t, os.WriteFile(p, []byte("{}"), 0o600))
		must(t, os.Chtimes(p, mt, mt))
	}
	f.e.Stdin = strings.NewReader(payload)
	f.run("limits", "statusline")
	for name, want := range map[string]bool{"oldpayload.json": false, "recent.json": true, ".s.json.ccma-tmp-1": false, ".s.json.ccma-tmp-2": true, "s1.json": true} {
		_, err := os.Stat(filepath.Join(dir, name))
		if (err == nil) != want {
			t.Errorf("%s exists=%v want %v", name, err == nil, want)
		}
	}
}

func TestStatuslineRunsCommandFirstAndSurvivesPanic(t *testing.T) {
	f := limitsFixture(t)
	f.e.Stdin = strings.NewReader(limitedPayload("s", 100, 60))
	f.runOut = "line\n"
	f.e.Clock = nil // makes the recording step panic
	if code := f.run("limits", "statusline", "--", "x"); code != 0 {
		t.Fatalf("code %d", code)
	}
	if f.out.String() != "line\n" {
		t.Fatalf("stdout %q", f.out)
	}
	contains(t, f.errb.String(), "internal error")
}

func TestStatuslineLockWaitIsShort(t *testing.T) {
	f := limitsFixture(t)
	if w := f.e.Inputs().LockWait; w == 0 {
		t.Skip("no lock wait configured")
	}
	// record() clamps the wait; observed through a held lock that the fake clock sleeps past
	if limitsLockWait > 200*time.Millisecond {
		t.Fatal("limits lock wait above 200 ms")
	}
}
