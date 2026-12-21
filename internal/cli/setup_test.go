package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewriteJSONPrefix(t *testing.T) {
	in := `{ "b": "/h/.claude/plugins/x",  "/h/.claude/key": "/h/.claude/y",
 "n": 1.50, "list": ["/h/.claude/a", "/h/.claude", "/other/.claude/z", "/h/.claude/q\"<&>"], "e": "é"}`
	out, n, _, err := rewriteJSONPrefix([]byte(in), "/h/.claude/", "/h/.claude-w/")
	must(t, err)
	if n != 4 {
		t.Fatalf("n=%d\n%s", n, out)
	}
	want := `{ "b": "/h/.claude-w/plugins/x",  "/h/.claude/key": "/h/.claude-w/y",
 "n": 1.50, "list": ["/h/.claude-w/a", "/h/.claude", "/other/.claude/z", "/h/.claude-w/q\"<&>"], "e": "é"}`
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	if !json.Valid(out) {
		t.Fatal("output invalid")
	}
	if _, _, _, err := rewriteJSONPrefix([]byte(`{bad`), "a", "b"); err == nil {
		t.Fatal("invalid JSON must error")
	}
}

func setupFixture(t *testing.T) *fixture {
	f := newFixture(t)
	h := f.home
	f.write(".claude/settings.json", `{"x":"`+h+`/.claude/hooks/a.sh","keep":"`+h+`/.claude-other/z"}`)
	f.write(".claude/plugins/installed_plugins.json", `{"plugins":[{"installPath":"`+h+`/.claude/plugins/cache/p"}]}`)
	f.write(".claude/plugins/readme.txt", "not json")
	f.write(".claude/.credentials.json", `{"secret":"never touched"}`)
	f.write(".claude.json", `{"projects":{"`+h+`/.claude/x":{}},"installMethod":"`+h+`/.claude/local"}`)
	f.write(".claude-other/.claude.json", `{}`)
	must(t, os.MkdirAll(filepath.Join(h, ".claude-other", "skills"), 0o755))
	must(t, os.Symlink(h+"/.claude/skills/shared", filepath.Join(h, ".claude-other", "skills", "shared")))
	must(t, os.Symlink("/elsewhere/skill", filepath.Join(h, ".claude-other", "skills", "elsewhere")))
	return f
}

func TestSetupFullFlow(t *testing.T) {
	f := setupFixture(t)
	h := f.home
	credBefore, _ := os.ReadFile(h + "/.claude/.credentials.json")
	if code := f.run("setup", "main", "--yes"); code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, f.out, f.errb)
	}
	if got := f.slotName(); got != "main" {
		t.Fatalf("slot %s", got)
	}
	h = filepath.ToSlash(h)
	acct := filepath.ToSlash(f.dir("main"))
	if !strings.Contains(acct, "/claude-code-multi-account/homes/h.") {
		t.Fatalf("not a managed home: %s", acct)
	}
	read := func(p string) string { b, err := os.ReadFile(p); must(t, err); return string(b) }
	if s := read(acct + "/settings.json"); !strings.Contains(s, acct+"/hooks/a.sh") || !strings.Contains(s, h+"/.claude-other/z") {
		t.Errorf("settings: %s", s)
	}
	if s := read(acct + "/plugins/installed_plugins.json"); !strings.Contains(s, acct+"/plugins/cache/p") {
		t.Errorf("plugins: %s", s)
	}
	if s := read(acct + "/plugins/readme.txt"); s != "not json" {
		t.Errorf("readme touched: %s", s)
	}
	// ~/.claude.json is a link; the file behind it was rewritten in place, the link kept
	if fi, _ := os.Lstat(h + "/.claude.json"); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("~/.claude.json is not a link anymore")
	}
	if s := read(acct + "/.claude.json"); !strings.Contains(s, acct+"/local") || !strings.Contains(s, `"`+h+`/.claude/x"`) {
		t.Errorf("claude.json: %s", s) // the key keeps its old text, the value moves
	}
	if cred := read(acct + "/.credentials.json"); cred != string(credBefore) {
		t.Error("credentials changed")
	}
	// backups hold the originals
	bk, _ := filepath.Glob(acct + "/.claude-code-multi-account-backup-*")
	if len(bk) != 1 || !strings.HasSuffix(bk[0], "20261221T120000Z") {
		t.Fatalf("backup dirs %v", bk)
	}
	if s := read(bk[0] + "/settings.json"); !strings.Contains(s, h+"/.claude/hooks/a.sh") {
		t.Errorf("backup settings: %s", s)
	}
	if _, err := os.Stat(bk[0] + "/plugins/installed_plugins.json"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(bk[0] + "/.claude.json"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(bk[0] + "/.credentials.json"); err == nil {
		t.Error("credentials must never be copied")
	}
	// the link in the other account was repointed, the foreign one was not
	if tgt, _ := os.Readlink(h + "/.claude-other/skills/shared"); !same(tgt, acct+"/skills/shared") {
		t.Errorf("link target %s", tgt)
	}
	if tgt, _ := os.Readlink(h + "/.claude-other/skills/elsewhere"); !same(tgt, "/elsewhere/skill") {
		t.Errorf("foreign link changed: %s", tgt)
	}
	contains(t, f.out.String(), "adopted", "ccma shim", "undo")
}

func TestSetupLeavesLinksWithoutConsent(t *testing.T) {
	f := setupFixture(t)
	if code := f.run("setup", "main"); code != 0 { // not interactive, no --yes
		t.Fatalf("code %d %s", code, f.errb)
	}
	if tgt, _ := os.Readlink(f.home + "/.claude-other/skills/shared"); !same(tgt, f.home+"/.claude/skills/shared") {
		t.Errorf("link changed without consent: %s", tgt)
	}
	contains(t, f.out.String(), "left as they are")
}

func TestSetupInteractiveYes(t *testing.T) {
	f := setupFixture(t)
	f.e.Interactive = true
	f.e.Stdin = strings.NewReader("y\n")
	if code := f.run("setup", "main"); code != 0 {
		t.Fatalf("code %d %s", code, f.errb)
	}
	if tgt, _ := os.Readlink(f.home + "/.claude-other/skills/shared"); !same(tgt, f.dir("main")+"/skills/shared") {
		t.Errorf("link %s", tgt)
	}
}

func TestSetupRefusals(t *testing.T) {
	t.Run("claude running, even pinned", func(t *testing.T) {
		f := setupFixture(t)
		f.table.add(300, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": f.home + "/.claude-other"})
		if code := f.run("setup", "main", "--yes"); code != 1 {
			t.Fatalf("code %d", code)
		}
		contains(t, f.errb.String(), "pid 300")
		if f.slotName() != "(unmanaged)" {
			t.Fatal("slot changed")
		}
		if m, _ := filepath.Glob(f.home + "/.claude/.claude-code-multi-account-backup-*"); len(m) != 0 {
			t.Fatal("backup made despite refusal")
		}
	})
	t.Run("managed slot", func(t *testing.T) {
		f := useFixture(t)
		if code := f.run("setup", "x", "--yes"); code != 1 {
			t.Fatalf("code %d", code)
		}
	})
	t.Run("account exists", func(t *testing.T) {
		f := setupFixture(t)
		if code := f.run("setup", "other", "--yes"); code != 1 {
			t.Fatalf("code %d", code)
		}
		contains(t, f.errb.String(), "already exists")
	})
	t.Run("bad names", func(t *testing.T) {
		f := setupFixture(t)
		for _, n := range []string{"default", "../x", "a b"} {
			if code := f.run("setup", n, "--yes"); code != 1 {
				t.Errorf("%s: code %d", n, code)
			}
		}
	})
	t.Run("macOS", func(t *testing.T) {
		f := setupFixture(t)
		f.e.Platform = "darwin"
		if code := f.run("setup", "main", "--yes"); code != 1 {
			t.Fatalf("code %d", code)
		}
	})
}

func TestSetupReportsLegacy(t *testing.T) {
	f := setupFixture(t)
	f.write(".claude-account", "work")
	f.write(".claude-other/.multi-account.json", "{}")
	f.e.Vars["CLAUDE_MULTI_ACCOUNT"] = "x"
	if code := f.run("setup", "main", "--yes"); code != 0 {
		t.Fatalf("code %d %s", code, f.errb)
	}
	contains(t, f.out.String(), "~/.claude-account", "~/.claude-other/.multi-account.json", "CLAUDE_MULTI_ACCOUNT")
}
