package filestore

import (
	"bytes"
	"sync"

	"golang.org/x/sys/unix"
)

// Run in the scripts/vm guest only (the build machine is macOS; R29). The
// exhaustive enumeration covers Local over the fake file system; the calls
// below are the part it cannot see, and the tests named "Real" in this
// package and view's zz_rev6_linux_test.go run them on ext4, tmpfs and an
// overlay there.

func conv(st *unix.Stat_t) stat {
	return stat{
		kind: kindOf(st.Mode), dev: uint64(st.Dev), ino: st.Ino, size: st.Size,
		mtime: st.Mtim.Nano(), ctime: st.Ctim.Nano(),
		mode: st.Mode & 0o7777, uid: st.Uid, gid: st.Gid, nlink: uint64(st.Nlink),
	}
}

// A look is statx, for the birth time: an inode number is an identity only
// while the inode lives (ext4 hands the number of a removed directory to
// the next one made), so whatever is recognised later by its inode is
// recognised by number and birth time together (dirKey, inodeKey). Where
// the file system keeps no birth time it stays 0, and nothing is
// recognised by inode there. Without statx (a kernel before 4.11, or a
// sandbox that refuses the call) the look is fstat and the birth time 0.
const statxMask = unix.STATX_BASIC_STATS | unix.STATX_BTIME

var noStatx struct {
	sync.Once
	is bool
}

func statxAt(dirfd int, name string, flags int) (stat, bool, error) {
	noStatx.Do(func() {
		var sx unix.Statx_t
		err := unix.Statx(unix.AT_FDCWD, "/", 0, statxMask, &sx)
		noStatx.is = err == unix.ENOSYS || err == unix.EPERM
	})
	if noStatx.is {
		return stat{}, false, nil
	}
	var sx unix.Statx_t
	if err := retry(func() error { return unix.Statx(dirfd, name, flags, statxMask, &sx) }); err != nil {
		return stat{}, true, err
	}
	st := stat{
		kind: kindOf(uint32(sx.Mode)), dev: unix.Mkdev(sx.Dev_major, sx.Dev_minor), ino: sx.Ino, size: int64(sx.Size),
		mtime: sx.Mtime.Sec*1e9 + int64(sx.Mtime.Nsec), ctime: sx.Ctime.Sec*1e9 + int64(sx.Ctime.Nsec),
		mode: uint32(sx.Mode) & 0o7777, uid: sx.Uid, gid: sx.Gid, nlink: uint64(sx.Nlink),
	}
	if sx.Mask&unix.STATX_BTIME != 0 {
		st.btime = sx.Btime.Sec*1e9 + int64(sx.Btime.Nsec)
	}
	return st, true, nil
}

func (realSys) Fstatat(dirfd int, name string) (stat, error) {
	if st, ok, err := statxAt(dirfd, name, unix.AT_SYMLINK_NOFOLLOW); ok {
		return st, err
	}
	var st unix.Stat_t
	if err := retry(func() error { return unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return stat{}, err
	}
	return conv(&st), nil
}

func (realSys) Fstat(fd int) (stat, error) {
	if st, ok, err := statxAt(fd, "", unix.AT_EMPTY_PATH); ok {
		return st, err
	}
	var st unix.Stat_t
	if err := retry(func() error { return unix.Fstat(fd, &st) }); err != nil {
		return stat{}, err
	}
	return conv(&st), nil
}

func (realSys) StatPath(path string) (stat, error) {
	if st, ok, err := statxAt(unix.AT_FDCWD, path, 0); ok {
		return st, err
	}
	var st unix.Stat_t
	for {
		err := unix.Stat(path, &st)
		if err != unix.EINTR {
			if err != nil {
				return stat{}, err
			}
			return conv(&st), nil
		}
	}
}

const stRdonly = 1 // ST_RDONLY

// Fstatfs: a save asks for the exclusive rename (RENAME_NOREPLACE) and a
// volume that cannot do it answers EINVAL, upon which complete looks and
// renames plainly. Nothing is probed. Clone is not used.
func (realSys) Fstatfs(fd int) (volume, error) {
	var sf unix.Statfs_t
	if err := retry(func() error { return unix.Fstatfs(fd, &sf) }); err != nil {
		return volume{}, err
	}
	return volume{excl: true, readOnly: sf.Flags&stRdonly != 0}, nil
}

func (realSys) Cloneat(srcfd, dirfd int, to string) error { return unix.ENOTSUP }

func (realSys) Renameat(dirfd int, from, to string, how renameHow) error {
	return retry(func() error {
		switch how {
		case renameExcl:
			return unix.Renameat2(dirfd, from, dirfd, to, unix.RENAME_NOREPLACE)
		}
		return unix.Renameat(dirfd, from, dirfd, to)
	})
}

func (realSys) FullSync(fd int) (bool, error) {
	return true, retry(func() error { return unix.Fsync(fd) })
}

func skipXattr(string) bool { return false }

// SetAttrs copies extended attributes (POSIX ACLs are among them). An
// attribute the user may not set (security.*, trusted.*) is accepted only
// if the new file already has that value.
func (realSys) SetAttrs(fd int, x map[string][]byte, flags uint32) error {
	for k, v := range x {
		if err := unix.Fsetxattr(fd, k, v, 0); err != nil {
			if have, e := getXattr(fd, k); e == nil && bytes.Equal(have, v) {
				continue
			}
			return err
		}
	}
	return nil
}

func (realSys) Unprotect(fd int) error { return nil }

func (realSys) Spelling(dirfd int, name string) string { return name }
