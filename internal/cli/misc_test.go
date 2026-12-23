package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

func envMap(env []string) map[string]string {
	m := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

// realClaude creates an executable claude and a ccma shim in separate PATH directories, shim first.
func realClaude(t *testing.T, f *fixture) (shimDir, realPath string) {
	shimDir = filepath.Join(f.home, "shim")
	realDir := filepath.Join(f.home, "real")
	must(t, os.MkdirAll(shimDir, 0o755))
	must(t, os.MkdirAll(realDir, 0o755))
	must(t, os.WriteFile(filepath.Join(shimDir, claudeName), []byte("#!/bin/sh\nexec ccma exec -- \"$@\"\n"), 0o755))
	realPath = filepath.Join(realDir, claudeName)
	must(t, os.WriteFile(realPath, []byte("\x7fELFfake binary"), 0o755))
	f.e.Vars["PATH"] = shimDir + pathSep + realDir
	return
}

func TestExecPinsToActiveAccount(t *testing.T) {
	f := useFixture(t)
	_, real := realClaude(t, f)
	f.e.Vars["CLAUDE_SECURESTORAGE_CONFIG_DIR"] = ""
	if code := f.run("exec", "--", "--resume", "x"); code != 127 { // fake Exec returns nil, so we fall through
		t.Fatalf("code %d", code)
	}
	if len(f.execd) != 1 {
		t.Fatalf("exec calls %d", len(f.execd))
	}
	c := f.execd[0]
	if c.path != real || strings.Join(c.argv, " ") != "claude --resume x" {
		t.Fatalf("%+v", c)
	}
	m := envMap(c.env)
	if !same(m["CLAUDE_CONFIG_DIR"], f.home+"/.claude-work") {
		t.Errorf("config dir %q", m["CLAUDE_CONFIG_DIR"])
	}
	if _, ok := m["CLAUDE_SECURESTORAGE_CONFIG_DIR"]; ok {
		t.Error("secure storage var must be unset")
	}
}

func TestExecLeavesExplicitConfigDirAlone(t *testing.T) {
	f := useFixture(t)
	realClaude(t, f)
	f.e.Vars["CLAUDE_CONFIG_DIR"] = "/somewhere/else"
	f.run("exec")
	if m := envMap(f.execd[0].env); m["CLAUDE_CONFIG_DIR"] != "/somewhere/else" {
		t.Fatalf("changed: %q", m["CLAUDE_CONFIG_DIR"])
	}
}

func TestExecUnmanagedRunsUnchanged(t *testing.T) {
	f := newFixture(t)
	f.account("work", "w@example.com")
	realClaude(t, f)
	f.run("exec")
	if m := envMap(f.execd[0].env); m["CLAUDE_CONFIG_DIR"] != "" {
		t.Fatalf("set on unmanaged: %q", m["CLAUDE_CONFIG_DIR"])
	}
}

func TestFindClaudeSkipsSelfAndShims(t *testing.T) {
	f := newFixture(t)
	shimDir, real := realClaude(t, f)
	// a symlink named claude pointing at this binary
	self := filepath.Join(f.home, "bin")
	must(t, os.MkdirAll(self, 0o755))
	must(t, os.WriteFile(f.e.Executable, []byte("\x7fELFccma"), 0o755))
	must(t, os.Symlink(f.e.Executable, filepath.Join(self, claudeName)))
	f.e.Vars["PATH"] = self + pathSep + shimDir + pathSep + filepath.Dir(real)
	got, err := f.e.findClaude()
	must(t, err)
	if got != real {
		t.Fatalf("got %s want %s", got, real)
	}
	f.e.Vars["PATH"] = self + pathSep + shimDir
	if _, err := f.e.findClaude(); err == nil {
		t.Fatal("must not resolve to itself or a shim")
	}
	if code := f.run("exec"); code != 127 || len(f.execd) != 0 {
		t.Fatalf("code %d execd %d", code, len(f.execd))
	}
}

func TestFindClaudeOnWindows(t *testing.T) {
	f := newFixture(t)
	f.e.Platform = ma.PlatformWin32
	f.write("a/claude", "#!/bin/sh\n") // the npm package has this next to claude.cmd
	want := f.write("b/claude.exe", "MZ\x00")
	f.e.Vars["PATH"] = f.home + "/a" + pathSep + f.home + "/b"
	if got, err := f.e.findClaude(); err != nil || got != want {
		t.Fatalf("%q %v", got, err)
	}
	f.run("shim")
	contains(t, f.out.String(), "function claude { ccma exec -- @args }")
}

func TestRunAccountAndPool(t *testing.T) {
	f := useFixture(t)
	_, real := realClaude(t, f)
	f.write(".claude-personal/.claude-code-multi-account.json", `{"version":1,"pool":"p","priority":5}`)
	f.write(".claude-work/.claude-code-multi-account.json", `{"version":1,"pool":"p"}`)
	f.run("run", "personal", "--", "-p", "hi")
	c := f.execd[0]
	m := envMap(c.env)
	if c.path != real || !same(m["CLAUDE_CONFIG_DIR"], f.home+"/.claude-personal") || m["CLAUDE_CODE_MULTI_ACCOUNT"] != "personal" {
		t.Fatalf("%+v", c)
	}
	// pool: personal first; limit it and work is picked
	_, err := ma.MarkLimited(f.e.Inputs(), "personal", ma.LimitEntry{Window: "five_hour", Until: epoch.Add(time.Hour), UpdatedBy: "t"})
	must(t, err)
	f.execd = nil
	f.run("run", "@p")
	if m := envMap(f.execd[0].env); m["CLAUDE_CODE_MULTI_ACCOUNT"] != "work" {
		t.Fatalf("pool picked %q", m["CLAUDE_CODE_MULTI_ACCOUNT"])
	}
	if code := f.run("run", "nosuch"); code != 1 {
		t.Fatalf("code %d", code)
	}
	if code := f.run("run", "@empty"); code != 1 {
		t.Fatalf("code %d", code)
	}
}

func TestFindAndSessions(t *testing.T) {
	f := useFixture(t)
	sid := "aaaaaaaa-1111-2222-3333-444444444444"
	cwd := f.home + "/proj"
	f.write(".claude-work/projects/"+slugOf(cwd)+"/"+sid+".jsonl", `{"cwd":"`+cwd+`"}`+"\n")
	if code := f.run("find", sid); code != 0 {
		t.Fatalf("code %d %s", code, f.errb)
	}
	contains(t, f.out.String(), "work:"+sid, "cwd "+cwd)
	if code := f.run("find", "bbbbbbbb"); code != 1 {
		t.Fatalf("code %d", code)
	}
	if code := f.run("find", "bad/id"); code != 1 {
		t.Fatalf("code %d", code)
	}
	if code := f.run("sessions"); code != 0 {
		t.Fatalf("code %d", code)
	}
	contains(t, f.out.String(), "work:"+sid)
	f.run("sessions", "--cwd", "/nowhere")
	contains(t, f.out.String(), "no sessions")
}

func TestStatus(t *testing.T) {
	f := useFixture(t)
	_, err := ma.MarkLimited(f.e.Inputs(), "personal", ma.LimitEntry{Window: "five_hour", Until: epoch.Add(time.Hour), UpdatedBy: "t"})
	must(t, err)
	f.table.add(300, 1, "claude", map[string]string{})
	f.table.add(301, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": f.home + "/.claude-work"})
	if code := f.run("status"); code != 0 {
		t.Fatalf("code %d %s", code, f.errb)
	}
	contains(t, f.out.String(), "active account work", "w@example.com", "Org personal", "limited until 2026-12-21T13:00:00Z", "300: CLAUDE_CONFIG_DIR unset", "pinned: 1")
	if code := f.run("status", "--json"); code != 0 {
		t.Fatal(code)
	}
	var doc statusDoc
	must(t, json.Unmarshal(f.out.Bytes(), &doc))
	if doc.Slot.State != "managed" || len(doc.Processes) != 2 {
		t.Fatalf("%+v", doc)
	}
	var personal *statusAccount
	for i := range doc.Accounts {
		if doc.Accounts[i].Name == "personal" {
			personal = &doc.Accounts[i]
		}
	}
	if personal == nil || personal.Available || personal.AvailableAt == nil {
		t.Fatalf("%+v", doc.Accounts)
	}
}

type fakeMover struct{ got string }

func (m *fakeMover) Move(e *Env, ref ma.SessionRef, target string, yes, allowOrg bool) int {
	m.got = ref.Account + "/" + ref.SessionID + "/" + target
	return 0
}

func TestMoveWiring(t *testing.T) {
	f := useFixture(t)
	m := &fakeMover{}
	f.e.Mover = m
	f.write(".claude-work/projects/-x/abc.jsonl", "{}\n")
	if code := f.run("move", "work:abc", "personal", "--yes"); code != 0 || m.got != "work/abc/personal" {
		t.Fatalf("%d %q", code, m.got)
	}
	if code := f.run("move", "nocolon", "personal"); code != 1 {
		t.Fatalf("code %d", code)
	}
}

func TestShimOutput(t *testing.T) {
	f := newFixture(t)
	realClaude(t, f)
	if hostPlatform == ma.PlatformWin32 {
		t.Skip("PowerShell has its own text, see TestFindClaudeOnWindows")
	}
	if code := f.run("shim"); code != 0 {
		t.Fatal(code)
	}
	contains(t, f.out.String(), `claude() { command ccma exec -- "$@"; }`, "function claude", "command ccma exec -- $argv",
		f.home+"/.local/share/claude-code-multi-account/bin", "exec ccma exec", "never overwrite", f.home+"/real/claude")
	if strings.Contains(f.out.String(), "\u2014") {
		t.Fatal("em dash")
	}
}

func TestDispatch(t *testing.T) {
	f := newFixture(t)
	if code := f.run(); code != 2 {
		t.Fatal(code)
	}
	if code := f.run("bogus"); code != 2 {
		t.Fatal(code)
	}
	if code := f.run("help"); code != 0 {
		t.Fatal(code)
	}
}

// moveFixture: work holds a session sent to org-a; personal's login is in orgPersonal.
func moveFixture(t *testing.T, orgPersonal string) (*fixture, string) {
	f := newFixture(t)
	f.write(".claude-personal/.claude.json", `{"oauthAccount":{"emailAddress":"p@example.com","accountUuid":"uuid-p","organizationUuid":"`+orgPersonal+`"}}`)
	f.write(".claude-work/.claude.json", `{"oauthAccount":{"emailAddress":"w@example.com","accountUuid":"uuid-w","organizationUuid":"org-a"}}`)
	id := "11111111-2222-3333-4444-555555555555"
	cwd := filepath.Join(f.home, "proj")
	f.write(".claude-work/projects/"+slugOf(cwd)+"/"+id+".jsonl",
		`{"type":"session-owner","accountUuid":"uuid-w","organizationUuid":"org-a","sessionId":"`+id+`"}`+"\n"+
			`{"type":"user","cwd":"`+cwd+`"}`+"\n")
	return f, id
}

func TestMoveSameOrg(t *testing.T) {
	f, id := moveFixture(t, "org-a")
	if code := f.run("move", "work:"+id, "personal", "--yes"); code != 0 {
		t.Fatalf("code %d: %s", code, f.errb.String())
	}
	contains(t, f.out.String(), "moved work:"+id+" to personal", "--resume "+id+" --allow-account-switch", "cd "+f.home+"/proj")
	contains(t, f.out.String(), "continue it with: cd "+f.home+"/proj && ccma run personal -- --resume "+id)
	if _, err := os.Stat(filepath.Join(f.home, ".claude-personal/projects", slugOf(filepath.Join(f.home, "proj")), id+".jsonl")); err != nil {
		t.Fatal(err)
	}
	hops, err := os.ReadDir(filepath.Join(ma.OSDirs(f.e.Inputs()).State, "hops"))
	if err != nil || len(hops) != 1 {
		t.Fatalf("hops %v %v", hops, err)
	}
}

func TestMoveOtherOrgNeedsConsent(t *testing.T) {
	f, id := moveFixture(t, "org-b")
	if code := f.run("move", "work:"+id, "personal", "--yes"); code != 1 {
		t.Fatalf("code %d", code)
	}
	contains(t, f.out.String(), "admins may be able to read")
	contains(t, f.errb.String(), "--allow-org-change")
	if _, err := os.Stat(filepath.Join(f.home, ".claude-personal/projects")); !os.IsNotExist(err) {
		t.Fatalf("copied without consent: %v", err)
	}
	if code := f.run("move", "work:"+id, "personal", "--allow-org-change"); code != 0 {
		t.Fatalf("code %d: %s", code, f.errb.String())
	}
}

func TestMoveRefusesLive(t *testing.T) {
	f, id := moveFixture(t, "org-a")
	f.e.LibProcs = libTable{live: map[int]string{4242: "1"}}
	f.write(".claude-work/sessions/4242.json", `{"pid":4242,"sessionId":"`+id+`","procStart":"1"}`)
	if code := f.run("move", "work:"+id, "personal", "--yes"); code != 1 {
		t.Fatalf("code %d", code)
	}
	contains(t, f.errb.String(), "is running")
}

func TestMoveRefusesLiveTargetCopy(t *testing.T) {
	f, id := moveFixture(t, "org-a")
	f.e.LibProcs = libTable{live: map[int]string{4343: "1"}}
	f.write(".claude-personal/sessions/4343.json", `{"pid":4343,"sessionId":"`+id+`","procStart":"1"}`)
	if code := f.run("move", "work:"+id, "personal", "--yes"); code != 1 {
		t.Fatalf("code %d", code)
	}
	contains(t, f.errb.String(), "personal:"+id+" is running")
}
