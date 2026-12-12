//go:build darwin || linux

package filestore

import (
	"crypto/rand"
	"encoding/binary"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// realSys is the operating system. The calls that differ between macOS
// and Linux are in sys_darwin.go and sys_linux.go.
type realSys struct{}

var defaultHostSys sys = guardedSys{realSys{}}

func hostSys() sys { return defaultHostSys }

func retry(fn func() error) error {
	for {
		if err := fn(); err != unix.EINTR {
			return err
		}
	}
}

func (realSys) OpenDir(path string) (fd int, err error) {
	err = retry(func() error {
		fd, err = unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		return err
	})
	return fd, err
}

func (realSys) OpenDirat(dirfd int, name string) (fd int, err error) {
	err = retry(func() error {
		fd, err = unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		return err
	})
	return fd, err
}

// Mkdirat makes the folder name in dirfd (mkdirer: an exclusive create's
// missing folders, makeFolders).
func (realSys) Mkdirat(dirfd int, name string, perm uint32) error {
	return retry(func() error { return unix.Mkdirat(dirfd, name, perm) })
}

func kindOf(mode uint32) Kind {
	switch mode & unix.S_IFMT {
	case unix.S_IFREG:
		return Regular
	case unix.S_IFDIR:
		return Dir
	case unix.S_IFLNK:
		return Symlink
	case unix.S_IFIFO:
		return FIFO
	case unix.S_IFSOCK:
		return Socket
	case unix.S_IFCHR, unix.S_IFBLK:
		return Device
	}
	return Other
}

func (realSys) Readlinkat(dirfd int, name string) (string, error) {
	for n := 256; ; n *= 2 {
		buf := make([]byte, n)
		var m int
		err := retry(func() (err error) { m, err = unix.Readlinkat(dirfd, name, buf); return })
		if err != nil {
			return "", err
		}
		if m < n {
			return string(buf[:m]), nil
		}
	}
}

func (realSys) Faccessat(dirfd int, name string) error {
	return retry(func() error { return unix.Faccessat(dirfd, name, unix.W_OK, unix.AT_EACCESS) })
}

func (realSys) Openat(dirfd int, name string, how openHow, perm uint32) (fd int, err error) {
	flags := unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_NOCTTY
	switch how {
	case openRead:
		flags |= unix.O_RDONLY
	case openReadWrite:
		flags |= unix.O_RDWR
	case openCreate:
		flags |= unix.O_RDWR | unix.O_CREAT | unix.O_EXCL
	}
	err = retry(func() error {
		fd, err = unix.Openat(dirfd, name, flags, perm)
		return err
	})
	return fd, err
}

func (realSys) Pread(fd int, p []byte, off int64) (n int, err error) {
	err = retry(func() error { n, err = unix.Pread(fd, p, off); return err })
	return max(n, 0), err
}

func (realSys) Pwrite(fd int, p []byte, off int64) (n int, err error) {
	err = retry(func() error { n, err = unix.Pwrite(fd, p, off); return err })
	return max(n, 0), err
}

func (realSys) Ftruncate(fd int, size int64) error {
	return retry(func() error { return unix.Ftruncate(fd, size) })
}

func (realSys) Fchmod(fd int, mode uint32) error {
	return retry(func() error { return unix.Fchmod(fd, mode) })
}

func (realSys) Fchgrp(fd int, gid uint32) error {
	return retry(func() error { return unix.Fchown(fd, -1, int(gid)) })
}

func (realSys) TryLock(fd int, shared bool) error {
	how := unix.LOCK_EX
	if shared {
		how = unix.LOCK_SH
	}
	return retry(func() error { return unix.Flock(fd, how|unix.LOCK_NB) })
}

// Unlinkat: see sys. A look, then the unlink.
func (s realSys) Unlinkat(dirfd int, name string, is stat) error {
	st, err := s.Fstatat(dirfd, name)
	if err != nil {
		return err
	}
	if !st.sameFile(is) {
		return unix.ESTALE
	}
	if st.kind == Dir {
		return unix.EPERM
	}
	return retry(func() error { return unix.Unlinkat(dirfd, name, 0) })
}

func (s realSys) ReadDirNames(dirfd int, prefix string) ([]string, error) {
	fd, err := unix.Openat(dirfd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), ".")
	defer f.Close()
	var out []string
	for {
		names, err := f.Readdirnames(1024)
		for _, n := range names {
			if strings.HasPrefix(n, prefix) {
				out = append(out, n)
			}
		}
		if err != nil || len(names) == 0 {
			return out, nil
		}
	}
}

func (realSys) Close(fd int) error { return unix.Close(fd) }

func (realSys) Euid() uint32 { return uint32(os.Geteuid()) }

func (realSys) Rand() uint32 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return uint32(time.Now().UnixNano())
	}
	return binary.LittleEndian.Uint32(b[:])
}

func listXattrs(fd int) ([]string, error) {
	for n := 1024; ; n *= 4 {
		buf := make([]byte, n)
		m, err := unix.Flistxattr(fd, buf)
		if err == unix.ERANGE {
			continue
		}
		if err != nil {
			if err == unix.ENOTSUP {
				return nil, nil
			}
			return nil, err
		}
		var out []string
		for _, s := range strings.Split(string(buf[:m]), "\x00") {
			if s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	}
}

func getXattr(fd int, name string) ([]byte, error) {
	for n := 1024; ; n *= 4 {
		buf := make([]byte, n)
		m, err := unix.Fgetxattr(fd, name, buf)
		if err == unix.ERANGE {
			continue
		}
		if err != nil {
			return nil, err
		}
		return buf[:m], nil
	}
}

func (realSys) Xattrs(fd int) (map[string][]byte, error) {
	names, err := listXattrs(fd)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, n := range names {
		if skipXattr(n) {
			continue
		}
		v, err := getXattr(fd, n)
		if err != nil {
			return nil, err
		}
		out[n] = v
	}
	return out, nil
}
