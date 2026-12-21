package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"

	"github.com/PeterSR/claude-code-multi-account/internal/proc"
)

// pathSep separates the entries of PATH. claudeName is a program that a directory of PATH can hold.
var pathSep, claudeName = string(os.PathListSeparator), "claude"

// hostPlatform is what the commands are told they run on. On macOS that is Linux, where the slot and
// link aliases exist, since the file system behaves alike; tests about macOS set it themselves.
var hostPlatform = ma.PlatformLinux

func init() {
	if runtime.GOOS == "windows" {
		hostPlatform, claudeName = ma.PlatformWin32, "claude.exe"
	}
}

var epoch = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// fakeClock advances when slept on.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time        { return c.t }
func (c *fakeClock) Sleep(d time.Duration) { c.t = c.t.Add(d) }

// fakeTable is a fake process table that also acts as the signaller.
type fakeTable struct {
	procs      []proc.Proc
	envs       map[int]map[string]string
	unreadable map[int]bool
	stubborn   map[int]bool
	signals    []string
	respawn    *proc.Proc // appears after the first SIGTERM
	respawnEnv map[string]string
}

func newTable() *fakeTable {
	return &fakeTable{envs: map[int]map[string]string{}, unreadable: map[int]bool{}, stubborn: map[int]bool{}}
}

func (f *fakeTable) add(pid, ppid int, argv0 string, env map[string]string) {
	f.procs = append(f.procs, proc.Proc{PID: pid, PPID: ppid, Argv: []string{argv0}})
	f.envs[pid] = env
}

func (f *fakeTable) List() ([]proc.Proc, error) { return append([]proc.Proc{}, f.procs...), nil }
func (f *fakeTable) Environ(pid int) (map[string]string, error) {
	if f.unreadable[pid] {
		return nil, os.ErrPermission
	}
	return f.envs[pid], nil
}

func (f *fakeTable) signal(pid int, sig syscall.Signal) error {
	f.signals = append(f.signals, sig.String()+":"+itoa(pid))
	if sig != syscall.SIGTERM || f.stubborn[pid] {
		return nil
	}
	for i, p := range f.procs {
		if p.PID == pid {
			f.procs = append(f.procs[:i], f.procs[i+1:]...)
			break
		}
	}
	if f.respawn != nil {
		f.procs = append(f.procs, *f.respawn)
		f.envs[f.respawn.PID] = f.respawnEnv
		f.respawn = nil
	}
	return nil
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// libTable is the library process table: every pid is dead unless listed live.
type libTable struct{ live map[int]string }

func (l libTable) PidDomain() string { return "test" }
func (l libTable) Lookup(pid int) (ma.ProcessInfo, ma.LookupState) {
	if s, ok := l.live[pid]; ok {
		return ma.ProcessInfo{Start: &s}, ma.ProcFound
	}
	return ma.ProcessInfo{}, ma.ProcNone
}

type fixture struct {
	t      *testing.T
	home   string
	e      *Env
	out    *bytes.Buffer
	errb   *bytes.Buffer
	table  *fakeTable
	clock  *fakeClock
	execd  []execCall
	ran    []RunSpec
	runOut string
}

type execCall struct {
	path string
	argv []string
	env  []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home := t.TempDir()
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	f := &fixture{t: t, home: home, out: &bytes.Buffer{}, errb: &bytes.Buffer{}, table: newTable(), clock: &fakeClock{t: epoch}}
	f.e = &Env{
		Home: home, Cwd: filepath.Join(home, "proj"), Platform: hostPlatform,
		Vars:  map[string]string{"HOME": home, "PATH": ""},
		Stdin: strings.NewReader(""), Stdout: f.out, Stderr: f.errb,
		Procs: f.table, LibProcs: libTable{}, FS: ma.OSFS{}, Clock: f.clock, Sleep: f.clock.Sleep,
		Signal: f.table.signal,
		Exec: func(path string, argv, env []string) error {
			f.execd = append(f.execd, execCall{path, argv, env})
			return nil
		},
		Run: func(s RunSpec) error {
			f.ran = append(f.ran, s)
			if s.Stdout != nil {
				s.Stdout.Write([]byte(f.runOut))
			}
			return nil
		},
		Pid: 5000, Executable: filepath.Join(home, "bin", "ccma"),
	}
	return f
}

func (f *fixture) run(args ...string) int {
	f.out.Reset()
	f.errb.Reset()
	return Run(f.e, args)
}

func (f *fixture) write(rel, content string) string {
	f.t.Helper()
	p := filepath.Join(f.home, rel)
	if runtime.GOOS == "windows" && strings.Contains(filepath.Ext(rel), ".json") {
		// JSON needs backslashes escaped; Windows takes the other slash too
		content = regexp.MustCompile(regexp.QuoteMeta(f.home)+`[^"'; ]*`).ReplaceAllStringFunc(content, filepath.ToSlash)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return p
}

// account creates ~/.claude-<name> with a login identity.
func (f *fixture) account(name, email string) string {
	f.t.Helper()
	dir := filepath.Join(f.home, ".claude-"+name)
	f.write(".claude-"+name+"/.claude.json", `{"oauthAccount":{"emailAddress":"`+email+`","organizationName":"Org `+name+`","accountUuid":"uuid-`+name+`","organizationUuid":"org-`+name+`"}}`)
	return dir
}

// managed makes ~/.claude and ~/.claude.json links to the account.
func (f *fixture) managed(name string) {
	f.t.Helper()
	dir := filepath.Join(f.home, ".claude-"+name)
	must(f.t, os.Symlink(dir, filepath.Join(f.home, ".claude")))
	must(f.t, os.Symlink(filepath.Join(dir, ".claude.json"), filepath.Join(f.home, ".claude.json")))
}

func (f *fixture) slotName() string {
	f.t.Helper()
	s, err := ma.Slot(f.e.Inputs())
	must(f.t, err)
	if s.Name == nil {
		return "(" + s.State + ")"
	}
	return *s.Name
}

// dir is the directory an account is in.
func (f *fixture) dir(name string) string {
	f.t.Helper()
	h, err := f.e.home(name)
	must(f.t, err)
	if h == nil {
		f.t.Fatalf("no account %s", name)
	}
	return h.ConfigDir
}

// same compares paths whatever way they are spelled.
func same(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func contains(t *testing.T, s string, subs ...string) {
	t.Helper()
	for _, sub := range subs {
		if !strings.Contains(filepath.ToSlash(s), filepath.ToSlash(sub)) {
			t.Errorf("missing %q in:\n%s", sub, s)
		}
	}
}

type procOf = proc.Proc

func slugOf(cwd string) string { return ma.ProjectSlug(cwd) }
