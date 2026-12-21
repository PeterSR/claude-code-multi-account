//go:build !linux && !darwin && !windows

package proc

func system() Table { return nil }
