package filestore

import (
	"bytes"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
	"golang.org/x/text/unicode/norm"
)

func conv(st *unix.Stat_t) stat {
	return stat{
		kind: kindOf(uint32(st.Mode)), dev: uint64(st.Dev), ino: st.Ino, size: st.Size,
		mtime: st.Mtim.Nano(), ctime: st.Ctim.Nano(), btime: st.Btim.Nano(),
		mode: uint32(st.Mode) & 0o7777, uid: st.Uid, gid: st.Gid, flags: st.Flags, nlink: uint64(st.Nlink),
	}
}

func (realSys) Fstatat(dirfd int, name string) (stat, error) {
	var st unix.Stat_t
	if err := retry(func() error { return unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return stat{}, err
	}
	return conv(&st), nil
}

func (realSys) Fstat(fd int) (stat, error) {
	var st unix.Stat_t
	if err := retry(func() error { return unix.Fstat(fd, &st) }); err != nil {
		return stat{}, err
	}
	return conv(&st), nil
}

func (realSys) StatPath(path string) (stat, error) {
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

// Fstatfs: exclusive rename and clone are used on APFS and nowhere else.
// They are never tried on another volume (ruling R10: an exchange on a FAT
// volume hung this machine's kernel), so the type decides and nothing is
// measured.
func (realSys) Fstatfs(fd int) (volume, error) {
	var st unix.Statfs_t
	if err := retry(func() error { return unix.Fstatfs(fd, &st) }); err != nil {
		return volume{}, err
	}
	apfs := unix.ByteSliceToString(st.Fstypename[:]) == "apfs"
	return volume{excl: apfs, clone: apfs, readOnly: st.Flags&unix.MNT_RDONLY != 0}, nil
}

const cloneACL = 0x4 // CLONE_ACL of clonefile(2): copy the access control list too

func (realSys) Cloneat(srcfd, dirfd int, to string) error {
	return retry(func() error { return unix.Fclonefileat(srcfd, dirfd, to, cloneACL) })
}

func (realSys) Renameat(dirfd int, from, to string, how renameHow) error {
	return retry(func() error {
		switch how {
		case renameExcl:
			return unix.RenameatxNp(dirfd, from, dirfd, to, unix.RENAME_EXCL)
		}
		return unix.Renameat(dirfd, from, dirfd, to)
	})
}

// FullSync asks the drive to write its cache (F_FULLFSYNC); plain fsync on
// macOS does not. Where the volume refuses that, fsync, and say so.
func (realSys) FullSync(fd int) (bool, error) {
	err := retry(func() error { _, err := unix.FcntlInt(uintptr(fd), unix.F_FULLFSYNC, 0); return err })
	if err == nil {
		return true, nil
	}
	return false, retry(func() error { return unix.Fsync(fd) })
}

// com.apple.provenance is added by the system to files a sandboxed program
// wrote; it cannot be copied and is not the user's.
func skipXattr(name string) bool { return name == "com.apple.provenance" }

func (realSys) SetAttrs(fd int, x map[string][]byte, flags uint32) error {
	for k, v := range x {
		if err := unix.Fsetxattr(fd, k, v, 0); err != nil {
			return err
		}
	}
	if flags != 0 {
		return unix.Fchflags(fd, int(flags))
	}
	return nil
}

// Unprotect clears the file flags and removes the ACL through the
// descriptor. fchmod_extended(fd, uid, gid, mode, xsecurity) with
// xsecurity 1 is what acl_set_fd uses to remove an ACL; uid and gid are
// "no change" (KAUTH_UID_NONE).
func (realSys) Unprotect(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Flags != 0 {
		if err := unix.Fchflags(fd, 0); err != nil {
			return err
		}
	}
	const none = 4294967195 // KAUTH_UID_NONE, KAUTH_GID_NONE
	_, _, e := unix.Syscall6(unix.SYS_FCHMOD_EXTENDED, uintptr(fd), none, none, uintptr(st.Mode&0o7777), 1, 0)
	if e != 0 {
		return e
	}
	return nil
}

// sameSpelling: two names that a volume which ignores case and normal form
// takes for one entry. Narrower than what such a volume folds is fine: the
// name asked for is then used as it was written.
func sameSpelling(a, b string) bool {
	return strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}

// Spelling asks the kernel for the path of the entry (F_GETPATH), which
// has the spelling the directory stores. The kernel answers with a name
// the file has at that moment (another hard link, or the name it was just
// renamed to): the answer is used only if it differs from name in case
// and Unicode normal form only, and is an entry of this directory for the
// same file.
func (realSys) Spelling(dirfd int, name string) string {
	var want unix.Stat_t
	if unix.Fstatat(dirfd, name, &want, unix.AT_SYMLINK_NOFOLLOW) != nil || want.Mode&unix.S_IFMT != unix.S_IFREG {
		return name // only a regular file is ever opened, and never blocking
	}
	fd, err := unix.Openat(dirfd, name, unix.O_EVTONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return name
	}
	defer unix.Close(fd)
	buf := make([]byte, unix.PathMax)
	if _, _, e := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), unix.F_GETPATH, uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		return name
	}
	if i := bytes.IndexByte(buf, 0); i >= 0 {
		buf = buf[:i]
	}
	got := filepath.Base(string(buf))
	if got == name {
		return name
	}
	// The answer is the path of the file that was opened, as it is called
	// now: after a rename between the open and the question that is
	// another entry altogether (the old version moved aside by a program).
	// That it is an entry of this directory for
	// the same file proves nothing about the name that was asked for. So
	// the answer is taken only as another spelling of that name: equal to
	// it once case and Unicode normal form are set aside. Anything else is
	// a different name, whatever file it holds.
	if !sameSpelling(got, name) {
		return name
	}
	var st unix.Stat_t
	if unix.Fstatat(dirfd, got, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Ino != want.Ino || st.Dev != want.Dev {
		return name
	}
	return got
}
