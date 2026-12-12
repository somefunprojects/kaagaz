//go:build unix

package workspace

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Every read of the walk and of Recheck goes through these: a directory or
// file is opened relative to its parent's descriptor, one component at a
// time, never following a symlink (O_NOFOLLOW on each component) and never
// blocking (O_NONBLOCK); the root is opened by its realpath and its
// device and inode are compared with the workspace's ID.

const (
	dirFlags  = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	fileFlags = unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
)

func keyOfStat(st *unix.Stat_t) statKey {
	return statKey{size: st.Size, mtime: st.Mtim.Nano(), ctime: st.Ctim.Nano(), dev: uint64(st.Dev), ino: st.Ino}
}

func kindOfStat(st *unix.Stat_t) kind {
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		return kindFile
	case unix.S_IFDIR:
		return kindDir
	case unix.S_IFLNK:
		return kindSymlink
	}
	return kindSpecial
}

func retry(f func() error) error {
	for {
		if err := f(); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

// openRootDir opens id.Root and checks that it is still the directory the ID
// names (same device and inode); otherwise ErrWorkspaceChanged.
func openRootDir(id ID) (*os.File, error) {
	var fd int
	err := retry(func() (err error) { fd, err = unix.Open(id.Root, dirFlags, 0); return })
	if err != nil {
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			return nil, ErrWorkspaceChanged
		}
		return nil, &fs.PathError{Op: "open", Path: id.Root, Err: err}
	}
	var st unix.Stat_t
	if err := retry(func() error { return unix.Fstat(fd, &st) }); err != nil {
		unix.Close(fd)
		return nil, &fs.PathError{Op: "fstat", Path: id.Root, Err: err}
	}
	if uint64(st.Dev) != id.Dev || st.Ino != id.Ino {
		unix.Close(fd)
		return nil, ErrWorkspaceChanged
	}
	return os.NewFile(uintptr(fd), id.Root), nil
}

// at runs f with dir's descriptor, holding a reference to it for the call.
func at(dir *os.File, f func(fd int) error) error {
	rc, err := dir.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := rc.Control(func(fd uintptr) { ferr = f(int(fd)) }); err != nil {
		return err
	}
	return ferr
}

// statAt is lstat of name in dir.
func statAt(dir *os.File, name string) (kind, statKey, error) {
	var st unix.Stat_t
	err := at(dir, func(fd int) error {
		return retry(func() error { return unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) })
	})
	if err != nil {
		return 0, statKey{}, err
	}
	return kindOfStat(&st), keyOfStat(&st), nil
}

func openAt(dir *os.File, name string, flags int) (*os.File, error) {
	var nfd int
	err := at(dir, func(fd int) error {
		return retry(func() (err error) { nfd, err = unix.Openat(fd, name, flags, 0); return })
	})
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			err = gitobj.ErrNotRegular
		}
		return nil, &fs.PathError{Op: "openat", Path: name, Err: err}
	}
	return os.NewFile(uintptr(nfd), name), nil
}

// openDirAt opens the directory name in dir; a symlink is refused.
func openDirAt(dir *os.File, name string) (*os.File, error) {
	return openAt(dir, name, dirFlags)
}

// dupDir returns an independent *os.File referring to dir's open descriptor,
// without needing search permission on dir itself.
func dupDir(dir *os.File) (*os.File, error) {
	var nfd int
	err := at(dir, func(fd int) error {
		return retry(func() (err error) { nfd, err = unix.Dup(fd); return })
	})
	if err != nil {
		return nil, &fs.PathError{Op: "dup", Path: dir.Name(), Err: err}
	}
	unix.CloseOnExec(nfd)
	return os.NewFile(uintptr(nfd), dir.Name()), nil
}

// openFileAt opens the regular file name in dir and returns its stat key
// from the open descriptor; a symlink, FIFO or device is refused.
func openFileAt(dir *os.File, name string) (*os.File, statKey, error) {
	f, err := openAt(dir, name, fileFlags)
	if err != nil {
		return nil, statKey{}, err
	}
	var st unix.Stat_t
	err = at(f, func(fd int) error { return retry(func() error { return unix.Fstat(fd, &st) }) })
	if err == nil && kindOfStat(&st) != kindFile {
		err = gitobj.ErrNotRegular
	}
	if err != nil {
		f.Close()
		return nil, statKey{}, err
	}
	return f, keyOfStat(&st), nil
}

// fileKey is the stat key of an open file.
func fileKey(f *os.File) (statKey, error) {
	var st unix.Stat_t
	err := at(f, func(fd int) error { return retry(func() error { return unix.Fstat(fd, &st) }) })
	return keyOfStat(&st), err
}
