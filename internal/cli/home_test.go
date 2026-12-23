package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

const (
	acctA = "aaaaaaaa-0000-0000-0000-000000000001"
	acctB = "bbbbbbbb-0000-0000-0000-000000000002"
	orgA  = "0a0a0a0a-0000-0000-0000-00000000000a"
)

func (f *fixture) signIn(name, account, org string) {
	f.t.Helper()
	b := `{"oauthAccount":{"emailAddress":"` + account[:2] + `@example.com","organizationName":"Org","accountUuid":"` + account + `","organizationUuid":"` + org + `"}}`
	must(f.t, os.WriteFile(filepath.Join(f.dir(name), ".claude.json"), []byte(b), 0o600))
}

// managedFixture has the managed account work, also called caterflow, and the plain account personal.
func managedFixture(t *testing.T) *fixture {
	f := newFixture(t)
	if runtime.GOOS == "darwin" {
		f.e.Platform = ma.PlatformDarwin // names are files there, so this runs the real thing
	}
	f.ok("create", "work")
	f.signIn("work", acctA, orgA)
	f.ok("alias", "add", "work", "caterflow")
	f.account("personal", "p@example.com")
	f.signIn("personal", acctB, orgA)
	must(t, os.MkdirAll(f.e.Cwd, 0o755))
	realClaude(t, f)
	return f
}

func (f *fixture) ok(args ...string) {
	f.t.Helper()
	if code := f.run(args...); code != 0 {
		f.t.Fatalf("%v: code %d\n%s%s", args, code, f.out, f.errb)
	}
}

func (f *fixture) refused(args []string, why ...string) {
	f.t.Helper()
	if code := f.run(args...); code == 0 {
		f.t.Fatalf("%v went ahead\n%s", args, f.out)
	}
	contains(f.t, f.errb.String(), why...)
}

func (f *fixture) configDirOf(args ...string) string {
	f.t.Helper()
	f.execd = nil
	f.run(args...)
	if len(f.execd) != 1 {
		f.t.Fatalf("%v ran nothing: %s", args, f.errb)
	}
	return envMap(f.execd[0].env)["CLAUDE_CONFIG_DIR"]
}

func TestEveryReferenceStartsTheSameHome(t *testing.T) {
	f := managedFixture(t)
	dir := f.dir("work")
	id := filepath.Base(dir)
	for _, ref := range []string{"work", "caterflow", id, acctA, acctA + "." + orgA} {
		if got := f.configDirOf("run", ref); got != dir {
			t.Errorf("%s started in %s, want %s", ref, got, dir)
		}
	}
	f.ok("alias", "rename", "work", "nemlig")
	if got := f.configDirOf("run", "nemlig"); got != dir {
		t.Errorf("a rename changed the directory: %s", got)
	}
	f.refused([]string{"run", "work"}, "ACCOUNT_NOT_FOUND")
	f.ok("alias", "remove", "nemlig")
	f.refused([]string{"alias", "remove", "caterflow"}, "LAST_ALIAS")
	f.refused([]string{"alias", "rename", "personal", "x"}, "HOME_NOT_MANAGED", "ccma move-home")
}

func TestAmbiguousAccount(t *testing.T) {
	f := managedFixture(t)
	f.signIn("personal", acctA, orgA)
	f.refused([]string{"run", acctA}, "REFERENCE_AMBIGUOUS", "caterflow, personal")
	f.ok("limits", "set", acctA, "--until", "1h") // belongs to the login, so there is nothing to choose
}

func TestRenameRefusedWhileTheNameIsInUse(t *testing.T) {
	f := managedFixture(t)
	if f.e.Platform == ma.PlatformDarwin {
		f.ok("alias", "add", "work", "work", "--link", "--yes") // only a link can be in use
	}
	link := filepath.Join(f.home, ".claude-work")
	f.table.add(300, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": f.dir("work")})
	f.table.add(301, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": link})
	f.refused([]string{"alias", "rename", "work", "x"}, "in use", "pid 301")
	if strings.Contains(f.errb.String(), "pid 300") {
		t.Error("a claude in the directory itself does not use the name")
	}
	f.table.unreadable[301] = true
	f.refused([]string{"alias", "rename", "work", "x"}, "cannot be read")
	f.table.procs = f.table.procs[:1]
	f.write(".claude-personal/settings.json", `{"x":"`+f.home+`/.claude-work/hooks/a.sh"}`)
	f.refused([]string{"alias", "rename", "work", "x"}, "nothing was changed")
	contains(t, f.out.String(), ".claude-personal/settings.json")
	f.ok("alias", "rename", "work", "x", "--yes")
}

func TestAnotherLoginNeedsConsent(t *testing.T) {
	f := managedFixture(t)
	f.configDirOf("run", "work") // records who it is meant for
	f.signIn("work", acctB, orgA)
	f.ok("claim", "work", f.e.Cwd)
	f.execd = nil
	f.refused([]string{"exec"}, "LOGIN_MISMATCH", "ccma confirm")
	f.refused([]string{"run", "work"}, "bb@example.com", "nothing was started")
	if len(f.execd) != 0 {
		t.Fatal("started")
	}
	f.run("status")
	contains(t, f.out.String(), "NOT the login it is meant for (aaaaaaaa.0a0a0a0a)")
	f.ok("confirm", "work")
	if got := f.configDirOf("exec"); got != f.dir("work") {
		t.Errorf("claim: %s", got)
	}
}

func TestMoveHome(t *testing.T) {
	f := managedFixture(t)
	old := filepath.Join(f.home, ".claude-personal")
	f.write(".claude-personal/settings.json", `{"x":"`+f.home+`/.claude-personal/hooks/a.sh"}`)
	f.ok("claim", "personal", f.e.Cwd)
	f.table.add(300, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": f.dir("work")})
	f.refused([]string{"move-home", "personal", "--yes"}, "pid 300")
	f.table.procs = nil
	f.refused([]string{"move-home", "personal"}, "nothing was changed")
	if fi, err := os.Lstat(old); err != nil || !fi.IsDir() {
		t.Fatal("moved without consent")
	}
	f.ok("move-home", "personal", "--yes")
	dir := f.dir("personal")
	if !ma.ValidHomeID(filepath.Base(dir)) {
		t.Fatalf("in %s", dir)
	}
	_, err := os.Stat(old)
	if isMac := f.e.Platform == ma.PlatformDarwin; isMac != os.IsNotExist(err) {
		t.Errorf("the old path: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	contains(t, string(b), dir+"/hooks/a.sh")
	if bk, _ := filepath.Glob(filepath.Join(dir, ".claude-code-multi-account-backup-*", "settings.json")); len(bk) != 1 {
		t.Errorf("backups %v", bk)
	}
	if got := f.configDirOf("exec"); got != dir { // the claim moved along
		t.Errorf("claim: %s", got)
	}
	f.ok("alias", "rename", "personal", "private", "--yes")
	if f.dir("private") != dir {
		t.Error("the rename moved it")
	}
	f.ok("move-home", "private")
	contains(t, f.out.String(), "already has a fixed place")
}

func TestMoveHomeOfTheActiveAccount(t *testing.T) {
	f := useFixture(t)
	f.ok("move-home", "work", "--yes")
	target, err := os.Readlink(filepath.Join(f.home, ".claude"))
	must(t, err)
	if !same(target, f.dir("work")) || f.slotName() != "work" {
		t.Errorf("~/.claude links to %s, slot %s", target, f.slotName())
	}
	f.ok("alias", "rename", "work", "nemlig", "--yes")
	if f.slotName() != "nemlig" {
		t.Errorf("slot %s", f.slotName())
	}
}

func TestMoveHomeKeepsLinkedNames(t *testing.T) {
	f := newFixture(t)
	f.account("personal", "p@example.com")
	must(t, os.Symlink(filepath.Join(f.home, ".claude-personal"), filepath.Join(f.home, ".claude-p")))
	f.write(".claude-personal/.claude-code-multi-account-backup-20200101T000000Z/settings.json", "the original")
	f.ok("move-home", "personal", "--yes")
	dir := f.dir("p")
	f.ok("alias", "remove", "personal")
	if f.dir("p") != dir {
		t.Error("p broke")
	}
	if got, _ := os.Readlink(filepath.Join(f.home, ".claude-p")); !same(got, dir) {
		t.Errorf("p links to %s", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".claude-code-multi-account-backup-20200101T000000Z", "settings.json")); string(b) != "the original" {
		t.Errorf("an earlier backup was overwritten: %s", b)
	}
}

func TestUseAsksForAnotherLogin(t *testing.T) {
	f := useFixture(t)
	f.signIn("personal", acctA, orgA)
	f.ok("confirm", "personal")
	f.signIn("personal", acctB, orgA)
	f.refused([]string{"use", "personal"}, "ccma confirm personal")
	if f.slotName() != "work" {
		t.Error("switched")
	}
	f.ok("confirm", "personal")
	f.ok("use", "personal")
}

func TestHiddenSession(t *testing.T) {
	f := useFixture(t)
	f.e.Vars["CLAUDECODE"] = "1"
	f.refused([]string{"use", "personal"}, "cannot be found")
	f.table.add(5000, 100, "ccma", nil)
	f.table.add(100, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": f.dir("personal")})
	f.ok("use", "personal")
}

func TestPathsSpelledAnotherWay(t *testing.T) {
	f := newFixture(t)
	other := filepath.Join(t.TempDir(), "h")
	must(t, os.Symlink(f.home, other))
	for dir, want := range map[string]Class{filepath.Join(other, ".claude"): Blocker, ".claude": Blocker, filepath.Join(other, ".claude-work"): Pinned} {
		if got, _ := classify(f.home, map[string]string{"CLAUDE_CONFIG_DIR": dir}); got != want {
			t.Errorf("%s: %v", dir, got)
		}
	}
	if !sameEntry(filepath.Join(other, ".claude-work"), filepath.Join(f.home, ".claude-work")) {
		t.Error("one entry")
	}
}

func TestStatusShowsNamesAndHomes(t *testing.T) {
	f := managedFixture(t)
	f.signIn("personal", acctA, orgA)
	f.ok("status")
	contains(t, f.out.String(), " aa@example.com  Org  (aaaaaaaa.0a0a0a0a)\n   caterflow, work  available\n   personal  available\n")
	f.ok("status", "--json")
	var doc statusDoc
	must(t, json.Unmarshal(f.out.Bytes(), &doc))
	n := 0
	for _, h := range doc.Homes {
		if h.ID != nil && len(h.Aliases) == 2 {
			n++
		}
	}
	if n != 1 {
		t.Errorf("homes %+v", doc.Homes)
	}
	text, err := f.e.contextText(nil)
	must(t, err)
	contains(t, text, "not known on which", "caterflow or work (~/")
}

func TestMacLinkIsAskedFor(t *testing.T) {
	if hostPlatform == ma.PlatformWin32 {
		t.Skip("needs paths that macOS can have")
	}
	f := newFixture(t)
	f.e.Platform = ma.PlatformDarwin
	f.ok("create", "work")
	link := filepath.Join(f.home, ".claude-work")
	if _, err := os.Lstat(link); err == nil {
		t.Fatal("a link nobody asked for")
	}
	f.refused([]string{"alias", "add", "work", "work", "--link"}, "nothing was changed")
	f.ok("alias", "add", "work", "work", "--link", "--yes")
	contains(t, f.out.String(), "is called work")
	if _, err := os.Lstat(link); err != nil {
		t.Fatal(err)
	}
	f.ok("alias", "remove", "work", "--link")
	if _, err := os.Lstat(link); err == nil || f.dir("work") == "" {
		t.Fatal("only the link must go")
	}
}
