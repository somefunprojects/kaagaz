package filestore

// sys is everything Local asks of the operating system: the exact calls,
// nothing above them. Local is straight-line code over it, so a fake sys
// (memsys, in the tests) makes every call a numbered step at which a crash
// or another program can be placed, and the set of interleavings can be
// enumerated instead of sampled. The real implementations are in
// sys_unix.go and one file per system.
//
// Errors are syscall.Errno values (wrapped or not).
type sys interface {
	// OpenDir opens a directory; links in the path are followed.
	OpenDir(path string) (fd int, err error)
	// OpenDirat opens a subdirectory of dirfd without following a symlink
	// at name. A symlink returns syscall.ELOOP.
	OpenDirat(dirfd int, name string) (fd int, err error)
	// Fstatfs says what the volume holding fd can do.
	Fstatfs(fd int) (volume, error)
	// Fstatat never follows a link at name.
	Fstatat(dirfd int, name string) (stat, error)
	Readlinkat(dirfd int, name string) (string, error)
	// Faccessat: may the effective user write name ("." is the directory).
	Faccessat(dirfd int, name string) error
	// Openat never follows a link at name, never blocks on a FIFO and
	// never becomes the controlling terminal. perm is used by openCreate,
	// which fails if the name exists.
	Openat(dirfd int, name string, how openHow, perm uint32) (fd int, err error)
	Fstat(fd int) (stat, error)
	Pread(fd int, p []byte, off int64) (int, error)
	Pwrite(fd int, p []byte, off int64) (int, error)
	Ftruncate(fd int, size int64) error
	Fchmod(fd int, mode uint32) error
	Fchgrp(fd int, gid uint32) error
	// Xattrs and SetAttrs copy extended attributes and file flags by hand,
	// on volumes without clone.
	Xattrs(fd int) (map[string][]byte, error)
	SetAttrs(fd int, x map[string][]byte, flags uint32) error
	// Unprotect clears the flags and the ACL of fd's file: used only on a
	// temporary file of ours that inherited them and cannot be removed.
	Unprotect(fd int) error
	// TryLock takes an advisory lock without waiting. Only other kaagaz
	// processes look at it: it says "a running save holds this file".
	TryLock(fd int, shared bool) error
	// Cloneat makes the entry to in dirfd a copy-on-write clone of the
	// open file srcfd, with its attributes and ACL. The source is a
	// descriptor, not a name: what is cloned is the file that was opened
	// and hashed, whatever the name holds by now. It fails with EEXIST if
	// to exists, ENOTSUP without clones.
	Cloneat(srcfd, dirfd int, to string) error
	// Renameat renames within one directory.
	Renameat(dirfd int, from, to string, how renameHow) error
	// Unlinkat removes the entry name only if it is the file is (device
	// and inode): the caller proved something about a file, and a name
	// can hold another file by the time it is acted on. Whatever else is
	// under the name stays there and the answer is ESTALE. There is no call
	// that unlinks by identity: it is a look and then an unlink, with the
	// gap between the two (R25: careless programs, not hostile ones; the
	// names are our own temporary files).
	Unlinkat(dirfd int, name string, is stat) error
	// ReadDirNames lists the entries of the directory that start with
	// prefix.
	ReadDirNames(dirfd int, prefix string) ([]string, error)
	// Spelling returns the entry's name as the directory spells it (case,
	// Unicode normal form), or name if that cannot be told.
	Spelling(dirfd int, name string) string
	// FullSync flushes fd's file (for a directory: its entries) to the
	// device. full is false if only a weaker flush was possible.
	FullSync(fd int) (full bool, err error)
	Close(fd int) error
	Euid() uint32
	// Rand names temporary files.
	Rand() uint32
}

// pathStatter is the one-call stat of a path when no Root confinement or held
// folder applies: follows symlinks in the kernel without opening the parent
// directory or calling Spelling/F_GETPATH.
type pathStatter interface {
	StatPath(path string) (stat, error)
}

type openHow uint8

const (
	openRead openHow = iota
	openReadWrite
	openCreate // read and write, exclusive
)

type renameHow uint8

const (
	renamePlain renameHow = iota // replaces what is at the new name
	renameExcl                   // fails with EEXIST if the new name exists
)

// volume is what a file system can do. On macOS it is decided by the type
// and never by trying (ruling R10: an exchange on a FAT volume hung the
// kernel of this machine). On Linux the exclusive rename is asked for and
// a volume that cannot do it answers so (complete).
type volume struct {
	excl, clone bool
	strict      bool // an exclusive create (Expect.Exclusive): the exclusive rename or nothing
	readOnly    bool
}

// stat is what one look at an entry or descriptor returns. Access time is
// left out on purpose: reading a file must not look like a change.
type stat struct {
	kind                Kind
	dev, ino            uint64
	size                int64
	mtime, ctime, btime int64  // nanoseconds; btime (birth) is 0 where the file system keeps none
	mode                uint32 // permission, set-id and sticky bits
	uid, gid            uint32
	flags               uint32
	nlink               uint64
}

// sameFile: one inode.
func (a stat) sameFile(b stat) bool { return a.dev == b.dev && a.ino == b.ino }

// immutable flags (the BSD values; zero elsewhere): user and system
// immutable, user and system append-only.
const immutableFlags = 0x2 | 0x4 | 0x20000 | 0x40000
