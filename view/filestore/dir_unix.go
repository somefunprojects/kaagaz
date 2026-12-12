//go:build darwin || linux

package filestore

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// dirRemoved reports whether the directory open as fd was removed. A
// removed directory is empty and lists nothing at all, not even "." and
// ".." (measured on APFS after a real git checkout; on Linux a dead
// directory's listing fails ENOENT), while a live one lists at least those
// two: no write is needed to tell (review B3: an entry missing from a live
// renamed folder is not proof). nlink is not used: APFS reports 2 for a
// removed directory held open. Only for the operating system's
// descriptors; a test's fake sys is never "removed".
func dirRemoved(s sys, fd int) bool {
	if g, ok := s.(guardedSys); ok {
		s = g.s
	}
	if _, ok := s.(realSys); !ok {
		return false
	}
	f, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return errors.Is(err, syscall.ENOENT)
	}
	defer unix.Close(f)
	buf := make([]byte, 4096)
	n, err := unix.ReadDirent(f, buf)
	if err != nil {
		return errors.Is(err, syscall.ENOENT)
	}
	return n == 0
}

// dirBudget is half the soft open-file limit (Go raises it to the hard
// limit at start: syscall/rlimit.go), at least 64, at most 4096.
func dirBudget() int {
	var r unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &r); err != nil {
		return 64
	}
	n := r.Cur / 2
	switch {
	case n < 64:
		return 64
	case n > 4096:
		return 4096
	}
	return int(n)
}
