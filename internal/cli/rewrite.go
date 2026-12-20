package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// rewriteJSONPrefix rewrites every JSON string value (never an object key) that starts with from
// so it starts with to instead. It works on the text, so key order, spacing and numbers stay
// exactly as they were. It returns the new text and the number of values changed.
func rewriteJSONPrefix(data []byte, from, to string) ([]byte, int, error) {
	if !json.Valid(data) {
		return nil, 0, fmt.Errorf("not valid JSON")
	}
	var out bytes.Buffer
	n := 0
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
		if !isKey && json.Unmarshal(raw, &s) == nil && strings.HasPrefix(s, from) {
			var enc bytes.Buffer
			e := json.NewEncoder(&enc)
			e.SetEscapeHTML(false)
			_ = e.Encode(to + s[len(from):])
			out.Write(bytes.TrimRight(enc.Bytes(), "\n"))
			n++
		} else {
			out.Write(raw)
		}
		i = j + 1
	}
	return out.Bytes(), n, nil
}

// writeFileAtomic writes data to a temporary sibling and renames it over path, keeping the mode.
func writeFileAtomic(path string, data []byte) error {
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".ccma-tmp-*")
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
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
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

// rewriteFile applies rewriteJSONPrefix to a file and writes it back only when something changed.
func rewriteFile(path, from, to string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	out, n, err := rewriteJSONPrefix(data, from, to)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	return n, writeFileAtomic(path, out)
}
