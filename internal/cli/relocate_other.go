//go:build !linux

package cli

import (
	"fmt"
	"os"
	"path/filepath"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// relocate renames the directory and then makes its name. When it stops in between, the home has no
// name: `ccma status` shows its id, and `ccma alias add <id> <name>` gives it the name back.
func (e *Env) relocate(src, dst, name string) error {
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	_, err := ma.AddAlias(e.Inputs(), filepath.Base(dst), name, ma.AliasOptions{})
	if err == nil {
		return nil
	}
	if back := os.Rename(dst, src); back != nil {
		return fmt.Errorf("%w; the account is in %s now, because it could not be moved back: %v", err, dst, back)
	}
	return err
}
