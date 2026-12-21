package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// homeRefs are spellings of a directory in the home directory that cannot be rewritten safely; values
// holding one are listed for a manual edit.
func homeRefs(dir string) []string {
	base := "/" + path.Base(filepath.ToSlash(dir)) + "/"
	return []string{"~" + base, "$HOME" + base, "${HOME}" + base}
}

// replaceAll replaces every occurrence of from in s by to, except where the character before the
// match is part of a longer name (so "/mnt/home/u/.claude/" is not "/home/u/.claude/").
func replaceAll(s, from, to string) (string, int) {
	var b strings.Builder
	n := 0
	for {
		i := strings.Index(s, from)
		if i < 0 {
			break
		}
		b.WriteString(s[:i])
		if i > 0 && strings.IndexByte("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-.", s[i-1]) >= 0 {
			b.WriteString(from)
		} else {
			b.WriteString(to)
			n++
		}
		s = s[i+len(from):]
	}
	b.WriteString(s)
	return b.String(), n
}

// rewriteJSONPrefix rewrites every occurrence of from inside every JSON string value (never an
// object key) to to. It works on the text, so key order, spacing and numbers stay exactly as they
// were. It returns the new text, the number of values changed and the values (shortened) that
// contain a ~, $HOME or ${HOME} spelling of from and need a manual edit.
func rewriteJSONPrefix(data []byte, from, to string) ([]byte, int, []string, error) {
	if !json.Valid(data) {
		return nil, 0, nil, fmt.Errorf("not valid JSON")
	}
	var out bytes.Buffer
	n := 0
	var manual []string
	refs := homeRefs(from)
	for i := 0; i < len(data); {
		c := data[i]
		if c != '"' {
			out.WriteByte(c)
			i++
			continue
		}
		j := i + 1
		for j < len(data) && data[j] != '"' {
			if data[j] == '\\' {
				j++
			}
			j++
		}
		raw := data[i : j+1]
		k := j + 1
		for k < len(data) && (data[k] == ' ' || data[k] == '\t' || data[k] == '\n' || data[k] == '\r') {
			k++
		}
		isKey := k < len(data) && data[k] == ':'
		var s string
		wrote := false
		if !isKey && json.Unmarshal(raw, &s) == nil {
			for _, h := range refs {
				if strings.Contains(s, h) {
					manual = append(manual, shorten(s))
					break
				}
			}
			if r, cnt := replaceAll(s, from, to); cnt > 0 {
				var enc bytes.Buffer
				e := json.NewEncoder(&enc)
				e.SetEscapeHTML(false)
				_ = e.Encode(r)
				out.Write(bytes.TrimRight(enc.Bytes(), "\n"))
				n++
				wrote = true
			}
		}
		if !wrote {
			out.Write(raw)
		}
		i = j + 1
	}
	return out.Bytes(), n, manual, nil
}

func shorten(s string) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > 100 {
		return string(r[:100]) + "..."
	}
	return string(r)
}

// writeFileAtomic writes data to a temporary sibling and renames it over path, keeping the mode.
func writeFileAtomic(path string, data []byte) error { return writeFileAtomicSync(path, data, true) }

// writeFileAtomicSync is writeFileAtomic with the fsync optional.
func writeFileAtomicSync(path string, data []byte, sync bool) error {
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".claude-code-multi-account-tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if sync {
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// rewriteResult is what rewriteFile found.
type rewriteResult struct {
	N      int
	Manual []string
	// Symlink is true when the file is a link: it was scanned but never written.
	Symlink bool
}

// rewriteFile changes paths below oldDir to newDir in the values of a JSON file and writes it back only when something changed.
// A file that is itself a symbolic link is never written through; it is only scanned.
func rewriteFile(path, oldDir, newDir string) (rewriteResult, error) {
	var res rewriteResult
	fi, err := os.Lstat(path)
	if err != nil {
		return res, err
	}
	res.Symlink = fi.Mode()&os.ModeSymlink != 0
	data, err := os.ReadFile(path)
	if err != nil {
		return res, err
	}
	out, n, manual, err := rewriteJSONPrefix(data, filepath.ToSlash(oldDir)+"/", filepath.ToSlash(newDir)+"/")
	if err != nil {
		return res, err
	}
	res.N, res.Manual = n, manual
	if sep := string(filepath.Separator); sep != "/" { // both spellings are in use there
		if out, n, _, err = rewriteJSONPrefix(out, oldDir+sep, newDir+sep); err != nil {
			return res, err
		}
		res.N += n
	}
	if res.N == 0 || res.Symlink {
		return res, nil
	}
	return res, writeFileAtomic(path, out)
}
