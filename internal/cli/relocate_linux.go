package cli

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// relocate swaps the directory with a link that is already at its new place, in one step. The old
// path leads to the directory at every moment, also after a crash.
func (e *Env) relocate(src, dst, _ string) error {
	if err := os.Symlink(dst, dst); err != nil {
		return err
	}
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_EXCHANGE)
	if err == nil {
		return nil
	}
	_ = os.Remove(dst) // the link
	switch {
	case errors.Is(err, unix.EXDEV):
		return fmt.Errorf("%s and %s are on different filesystems", src, dst)
	case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOSYS):
		return fmt.Errorf("the filesystem of %s cannot swap a directory with a link", src)
	}
	return err
}
