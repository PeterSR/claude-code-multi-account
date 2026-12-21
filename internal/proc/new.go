package proc

import (
	"fmt"
	"runtime"
)

// New returns the process table of this system. Only Linux has one so far. Elsewhere every call is an
// error, so a command that has to know what runs refuses instead of assuming that nothing does.
func New() Table {
	if runtime.GOOS == "linux" {
		return NewLinux()
	}
	return unsupported{}
}

type unsupported struct{}

func (unsupported) err() error {
	return fmt.Errorf("finding processes is not supported on %s yet", runtime.GOOS)
}
func (u unsupported) List() ([]Proc, error)                  { return nil, u.err() }
func (u unsupported) Environ(int) (map[string]string, error) { return nil, u.err() }
func (u unsupported) Parent(int) (int, error)                { return 0, u.err() }
