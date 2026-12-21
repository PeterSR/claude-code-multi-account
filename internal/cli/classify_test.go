package cli

import "testing"

func TestClassify(t *testing.T) {
	h := t.TempDir() // absolute on every system
	cases := []struct {
		name string
		env  map[string]string
		want Class
	}{
		{"unset", map[string]string{}, Blocker},
		{"nil env", nil, Blocker},
		{"empty", map[string]string{"CLAUDE_CONFIG_DIR": ""}, Blocker},
		{"slot path", map[string]string{"CLAUDE_CONFIG_DIR": h + "/.claude"}, Blocker},
		{"slot path trailing slash", map[string]string{"CLAUDE_CONFIG_DIR": h + "/.claude/"}, Blocker},
		{"account", map[string]string{"CLAUDE_CONFIG_DIR": h + "/.claude-work"}, Pinned},
		{"account but secure storage empty", map[string]string{"CLAUDE_CONFIG_DIR": h + "/.claude-work", "CLAUDE_SECURESTORAGE_CONFIG_DIR": ""}, Blocker},
		{"account but secure storage slot", map[string]string{"CLAUDE_CONFIG_DIR": h + "/.claude-work", "CLAUDE_SECURESTORAGE_CONFIG_DIR": h + "/.claude"}, Blocker},
		{"account and secure storage account", map[string]string{"CLAUDE_CONFIG_DIR": h + "/.claude-work", "CLAUDE_SECURESTORAGE_CONFIG_DIR": h + "/.claude-work"}, Pinned},
	}
	for _, c := range cases {
		if got, _ := classify(h, c.env); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestScanClaudeAncestorsAndUnreadable(t *testing.T) {
	f := newFixture(t)
	f.table.add(100, 1, "claude", map[string]string{}) // ancestor chain: 5000 -> 200 -> 100
	f.table.add(200, 100, "bash", nil)
	f.table.add(5000, 200, "ccma", nil)
	f.table.add(300, 1, "claude", map[string]string{"CLAUDE_CONFIG_DIR": f.home + "/.claude-a"})
	f.table.add(400, 1, "claude", nil)
	f.table.unreadable[400] = true
	ps, err := f.e.ScanClaude()
	must(t, err)
	if len(ps) != 3 {
		t.Fatalf("got %d procs: %+v", len(ps), ps)
	}
	by := map[int]CProc{}
	for _, p := range ps {
		by[p.PID] = p
	}
	if !by[100].Ancestor || by[100].Class != Blocker {
		t.Errorf("100 should be an ancestor blocker: %+v", by[100])
	}
	if by[300].Class != Pinned || by[300].Ancestor {
		t.Errorf("300: %+v", by[300])
	}
	if by[400].Class != Blocker || by[400].Why != "environment unreadable" {
		t.Errorf("400: %+v", by[400])
	}
}
