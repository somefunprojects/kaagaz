package comments

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// FS is the part of a file system a FileJournal uses. OS is the real one; a
// test passes one that fails or stops at a chosen step (FileOptions.FS).
type FS interface {
	MkdirAll(dir string, perm os.FileMode) error
	// Stat is os.Stat.
	Stat(name string) (os.FileInfo, error)
	// Lock takes an exclusive advisory lock named by a file and returns
	// its release. It returns ErrLocked if another holder has it.
	Lock(name string) (unlock func(), err error)
	// OpenAppend opens name for reading and appending. With create it
	// makes the file; with excl it fails if the file exists.
	OpenAppend(name string, create, excl bool) (File, error)
	ReadFile(name string) ([]byte, error)
	Rename(from, to string) error
	Remove(name string) error
	// Glob lists files matching pattern (filepath.Glob).
	Glob(pattern string) ([]string, error)
	// SyncDir makes a rename in dir, or an entry created in it, durable.
	SyncDir(dir string) error
}

// File is an open journal file.
type File interface {
	io.Writer
	Sync() error
	Truncate(size int64) error
	Close() error
}

// OS is the real file system.
type OS struct{}

func (OS) MkdirAll(dir string, perm os.FileMode) error { return diskguard.MkdirAll(dir, perm) }

func (OS) Lock(name string) (func(), error) {
	f, err := diskguard.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() { unlockFile(f); f.Close() }, nil
}

// LockFile takes an exclusive advisory lock on f, opened by the caller
// (through an os.Root, say), and returns its release, which also closes
// f. ErrLocked if another holder has it. Where there is no advisory lock
// (not unix) it takes none, as OS.Lock.
func LockFile(f *os.File) (func(), error) {
	if err := lockFile(f); err != nil {
		return nil, err
	}
	return func() { unlockFile(f); f.Close() }, nil
}

func (OS) OpenAppend(name string, create, excl bool) (File, error) {
	flag := os.O_RDWR | os.O_APPEND
	if create {
		flag |= os.O_CREATE
	}
	if excl {
		flag |= os.O_EXCL
	}
	return diskguard.OpenFile(name, flag, 0o600)
}

func (OS) Stat(name string) (os.FileInfo, error) { return diskguard.Stat(name) }
func (OS) ReadFile(name string) ([]byte, error)  { return diskguard.ReadFile(name) }
func (OS) Rename(from, to string) error          { return diskguard.Rename(from, to) }
func (OS) Remove(name string) error              { return diskguard.Remove(name) }
func (OS) Glob(pattern string) ([]string, error) { return diskguard.Glob(pattern) }

func (OS) SyncDir(dir string) error {
	d, err := diskguard.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	diskguard.Touch("fsync", dir)
	return d.Sync()
}

// Canonical returns the one spelling of a directory that identifies it:
// absolute, symbolic links resolved, and every component spelled as its
// parent directory lists it. On a volume that ignores case (or Unicode
// normal form) "/Users/me/Code/x" and "/users/me/code/x" therefore give the
// same result. A path that does not exist is only made absolute and clean:
// there is nothing on disk to take the spelling from.
//
// A component's spelling is read from its parent's listing once and then
// remembered against the parent's identity and change stamp (device, inode,
// ctime, mtime; see spellings): a rename, removal or creation in the parent
// changes its ctime, so a remembered answer is used only while the listing it
// came from is still the parent's listing. Each call still Lstats every
// component.
func Canonical(dir string) (string, error) {
	abs, err := diskguard.Abs(dir)
	if err != nil {
		return "", err
	}
	real, err := diskguard.EvalSymlinks(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return abs, nil
		}
		return "", err
	}
	vol := filepath.VolumeName(real)
	rest := strings.TrimPrefix(real[len(vol):], string(filepath.Separator))
	out := vol + string(filepath.Separator)
	if rest == "" {
		return out, nil
	}
	if got, ok := truePath(real); ok {
		return got, nil
	}
	// The parent's stamp is taken before its listing is read, so a change
	// that lands between the two leaves a stamp older than the listing and
	// the next call reads it again.
	parentInfo, err := diskguard.Lstat(out)
	if err != nil {
		parentInfo = nil
	}
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		var name string
		name, parentInfo = onDisk(out, parentInfo, part)
		out = filepath.Join(out, name)
	}
	return out, nil
}

// spellings remembers onDisk's answers: for a parent directory (device and
// inode) and a name, the spelling its listing gave and the parent's stamp
// (ctime and mtime) taken before that listing. An answer is used only when
// the parent's stamp is unchanged; any entry added, removed or renamed in it
// (a case-only or normal-form rename included) moves its ctime, which no
// program can set back. Bounded: past spellingsMax answers it starts over.
var spellings struct {
	mu sync.Mutex
	m  map[spellKey]spellVal
}

const spellingsMax = 4096

type spellKey struct {
	dir  dirID
	name string
}

type spellVal struct {
	stamp   dirStamp
	spelled string
}

// forgetSpellings empties the remembered spellings (tests, benchmarks).
func forgetSpellings() {
	spellings.mu.Lock()
	spellings.m = nil
	spellings.mu.Unlock()
}

// onDisk returns the name under which parent lists the entry reached by
// name, or name itself if that cannot be found out, and the entry's Lstat
// (nil if it failed). parentInfo is parent's Lstat, taken before this call;
// nil or not a directory means nothing is remembered for it.
func onDisk(parent string, parentInfo os.FileInfo, name string) (string, os.FileInfo) {
	want, err := diskguard.Lstat(filepath.Join(parent, name))
	if err != nil {
		return name, nil
	}
	var key spellKey
	var stamp dirStamp
	keep := false
	if parentInfo != nil && parentInfo.IsDir() {
		var id dirID
		if id, stamp, keep = stampOf(parentInfo); keep {
			key = spellKey{id, name}
			spellings.mu.Lock()
			v, hit := spellings.m[key]
			spellings.mu.Unlock()
			if hit && v.stamp == stamp {
				return v.spelled, want
			}
		}
	}
	spelled, found := listed(parent, name, want)
	if found && keep {
		spellings.mu.Lock()
		if spellings.m == nil || len(spellings.m) >= spellingsMax {
			spellings.m = make(map[spellKey]spellVal)
		}
		spellings.m[key] = spellVal{stamp, spelled}
		spellings.mu.Unlock()
	}
	return spelled, want
}

// listed reads parent's listing for the entry that is want (reached by
// name): name itself if parent lists it so, else the listed name of the
// same file. found is false when the listing could not be read or holds no
// such entry; the answer is then name.
func listed(parent, name string, want os.FileInfo) (string, bool) {
	entries, err := diskguard.ReadDir(parent)
	if err != nil {
		return name, false
	}
	// The exact name first: it needs no Lstat of the other entries.
	for _, e := range entries {
		if e.Name() == name {
			return name, true
		}
	}
	// Likely spellings first (another case), then every entry (another
	// normal form, of any length).
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			if info, err := e.Info(); err == nil && os.SameFile(want, info) {
				return e.Name(), true
			}
		}
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && os.SameFile(want, info) {
			return e.Name(), true
		}
	}
	return name, false
}
