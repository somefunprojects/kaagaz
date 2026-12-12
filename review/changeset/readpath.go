package changeset

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Reading the working side. Git's listing (Options.Git, fromgit.go) names
// the paths of the working tree that differ from the base or that it does
// not track; each is read from disk here, one path at a time (ruling R22):
//
//   - Regular files and symlinks are read once, into the SHA-256 hasher and,
//     when the file may be shown, into memory for the diff, from the same
//     read (R22.5). Every other object (FIFO, socket, device) is recorded by
//     type and never opened.
//   - A name ".git" is one opaque unit (TypeRepoMeta): no byte inside it is
//     read, hashed or counted (ruling B-d); its sum is of the names, sizes
//     and times of its Internals, never parsed.
//   - Anything that cannot be read is TypeUnreadable.
//
// Nothing here can block on what the agent puts in the tree: files are
// opened non-blocking and without following a symlink, the type is checked
// on the open descriptor (gitobj.OpenRegular), and every listing and read
// runs under the load's one budget (gitobj.Budget).
//
// Reading while an agent writes. A path is stable only on evidence that
// nothing wrote it while it was read; equal content is not that evidence.
// The evidence is the stat of the object (device, inode, type and bits,
// size, mtime and ctime in nanoseconds), taken on the open descriptor before
// and after every read, all of them equal: every write moves ctime forward,
// so equal stats bracket an interval with no write. Any difference makes the
// path a TypeScanChanged entry: an atom that cannot be marked. Stat data
// never decides that two things are equal; it decides only that they may not
// be called stable. A path that disappears or is replaced between the moment
// it was lstat'ed and the moment it is read is the same case: changed during
// scan, never unreadable (goneOrReplaced). Unreadable is kept for an object
// that is still the one seen and still cannot be read (permissions, I/O).
//
// A path still changing is read again, at most maxScans passes, with a
// pause before each repeat (scanPauseBefore): a repository whose git runs
// its background clean-up after a commit (auto gc, pack-refs, prune) changes
// for a few seconds and then settles. What still changed in the last pass
// stays scan-changed.

const maxScans = 8

// scanPauseBefore is the pause before pass n (n >= 2): 50 ms doubling, so
// the seven repeats span 6.35 s of pauses in all.
func scanPauseBefore(n int) time.Duration {
	return 50 * time.Millisecond << (n - 2)
}

// scanWait waits d or until ctx is done. A variable for tests, which count
// the pauses asked for instead of waiting them.
var scanWait = func(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// fileStat identifies a version of a file on disk.
type fileStat struct {
	present      bool
	mode         fs.FileMode
	size         int64
	mtime, ctime int64
	dev, ino     uint64
}

func statOf(fi fs.FileInfo) fileStat {
	dev, ino, ctime := sysStat(fi)
	return fileStat{present: true, mode: fi.Mode(), size: fi.Size(), mtime: fi.ModTime().UnixNano(), ctime: ctime, dev: dev, ino: ino}
}

func lstatOf(path string) fileStat {
	fi, err := diskguard.Lstat(path)
	if err != nil {
		return fileStat{}
	}
	return statOf(fi)
}

// sameObject reports whether two stats name the same object of the same
// type: used for directories, whose times change with their entries.
func (s fileStat) sameObject(t fileStat) bool {
	return s.present && t.present && s.dev == t.dev && s.ino == t.ino && s.mode.Type() == t.mode.Type()
}

// oneName: one object, one name (links: s's), found by two spellings.
func (s fileStat) oneName(t fileStat, links uint64) bool { return links == 1 && s.sameObject(t) }

// Default examination limits for a directory tree absent from the base.
const (
	DefaultExamineFiles = 20000
	DefaultExamineBytes = 1 << 30
)

// walker reads the paths of the working tree a load names into a manifest.
type walker struct {
	top string
	b   *gitobj.Budget
	// maxScans: Options.MaxScans (0: the package's maxScans)
	maxScans int
	// base is the manifest the working side is compared with: a file
	// whose content equals the base's is not kept in memory.
	base *Manifest
	// retainMax is the largest file whose bytes are kept for showing;
	// larger ones are only hashed.
	retainMax int64
	// loadBytes bounds the bytes kept in memory (Options.LoadBytes).
	loadBytes int64

	m      *Manifest
	data   map[string][]byte   // bytes of files that may be shown
	over   map[string]bool     // files whose bytes were not kept: loadBytes used up
	first  map[string]fileStat // stat of each entry as read
	gone   []string            // listed files deleted before they were read
	loaded int64
	// gitIDs: of a file git named the blob of (git's list: path -> the
	// id's length), the git id of the bytes as read, kept or not (R115)
	gitIDs map[string]string
	idLen  map[string]int
}

// TopPath is the manifest path of the top directory itself: the row of a
// confined root git lists as untracked whole and too large to examine, and
// what Moved returns when git's re-list fails. No entry below the top has it.
const TopPath = "."

// Test seams: tests use them to change the tree at a chosen moment of a read.
var (
	// testHookAfterOpen runs in every read of a regular file, between the
	// fstat of the descriptor and the read (full path).
	testHookAfterOpen func(full string)
	// testHookBeforeOpen runs before every open of a file to read it
	// (full path).
	testHookBeforeOpen func(full string)
)

// goneOrReplaced reports whether err, from opening, listing or reading the
// object at full that was seen as seen, means the object went away or was
// replaced in between (removed, renamed over, a directory in its path
// replaced, another type put there) rather than that it cannot be read.
func goneOrReplaced(full string, seen fileStat, err error) bool {
	if errors.Is(err, errChanged) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return true
	}
	return !lstatOf(full).sameObject(seen)
}

func beforeOpen(full string) {
	if testHookBeforeOpen != nil {
		testHookBeforeOpen(full)
	}
}

func (w *walker) abs(p string) string {
	return filepath.Join(w.top, filepath.FromSlash(strings.TrimSuffix(p, "/")))
}

// listDir returns the names in the directory at full, sorted, without
// blocking and within the budget.
func listDir(b *gitobj.Budget, full string) ([]string, error) {
	names, err := gitobj.GuardValue(b, func() ([]string, error) {
		f, err := gitobj.OpenDir(full)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return f.Readdirnames(-1)
	})
	if err != nil {
		return nil, err
	}
	if err := b.Spend(int64(len(names)) + 1); err != nil {
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}

// isDotGit reports whether name is a repository's metadata directory or
// file: exactly ".git", on any file system. A case variant (".GIT") is
// walked as worktree content even where the file system folds case and git
// would open it: over-showing is the safe direction (ruling B-d).
func isDotGit(name string) bool { return name == ".git" }

// pause waits d before a repeated pass, or until ctx is done or the
// budget's deadline comes.
func (w *walker) pause(ctx context.Context, d time.Duration) {
	if dl, ok := w.b.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, dl)
		defer cancel()
	}
	scanWait(ctx, d)
}

func scanChanged(why string) MEntry {
	return MEntry{Type: TypeScanChanged, Detail: "changed during scan: " + why}
}

func unreadable(why string) MEntry {
	return MEntry{Type: TypeUnreadable, Detail: why}
}

// describe returns the entry of a non-content object: its sum covers its
// type, so that two such objects differ when their types do.
func describe(t EntryType, detail string) MEntry {
	return MEntry{Type: t, Detail: detail, Sum: SumOf([]byte(t.String() + "\x00" + detail))}
}

// readEntry reads one file or symlink once: its hash, its size, the stat of
// what was read, and its bytes when it is small enough to be shown.
func (w *walker) readEntry(rel string) (MEntry, []byte, fileStat) {
	e, data, st, _ := w.readEntryID(rel, 0)
	return e, data, st
}

// readEntryID is readEntry that also takes, of a regular file, git's blob
// id of the bytes read (idLen hex digits: 40 or 64; 0: none), in the same
// read.
func (w *walker) readEntryID(rel string, idLen int) (MEntry, []byte, fileStat, string) {
	full := w.abs(rel)
	before := lstatOf(full)
	if !before.present {
		return scanChanged("removed while it was scanned"), nil, before, ""
	}
	if before.mode&fs.ModeSymlink != 0 {
		t, err := diskguard.Readlink(full)
		after := lstatOf(full)
		if err != nil {
			if !after.present || after.mode&fs.ModeSymlink == 0 {
				return scanChanged("no longer a symlink when it was read"), nil, after, ""
			}
			return unreadable(pathless(err).Error()), nil, after, ""
		}
		if after != before {
			return scanChanged("the symlink changed while it was read"), nil, after, ""
		}
		data := []byte(filepath.ToSlash(t))
		return MEntry{Type: TypeSymlink, Mode: ModeSymlink, Size: int64(len(data)), Sum: SumOf(data)}, data, after, ""
	}
	e, data, st, id, err := w.hashFileID(full, true, idLen)
	if err != nil {
		if errors.Is(err, errChanged) {
			return scanChanged(err.Error()), nil, st, ""
		}
		if goneOrReplaced(full, before, err) {
			return scanChanged("removed or replaced while it was read: " + pathless(err).Error()), nil, st, ""
		}
		return unreadable(pathless(err).Error()), nil, st, ""
	}
	if !st.sameObject(before) {
		return scanChanged("replaced while it was read"), nil, st, ""
	}
	return e, data, st, id
}

// errChanged: the file was not what it was a moment before.
var errChanged = errors.New("the file changed while it was read")

// hashFile reads a regular file once: SHA-256 and size, the fstat of the
// descriptor read, and the bytes when buffer is set and the file is at most
// retainMax bytes. The descriptor's fstat is taken before and after the
// read; if they differ in anything (size, times, inode, bits) the file was
// written while it was read: errChanged, whatever the bytes. A FIFO, device
// or symlink swapped in is refused without blocking.
func (w *walker) hashFile(full string, buffer bool) (MEntry, []byte, fileStat, error) {
	e, data, st, _, err := w.hashFileID(full, buffer, 0)
	return e, data, st, err
}

// hashFileID is hashFile that also takes git's blob id of the bytes (idLen
// hex digits: 40 SHA-1, 64 SHA-256; 0: none) in the same read, whatever
// the file's size: nothing more is read or kept.
func (w *walker) hashFileID(full string, buffer bool, idLen int) (MEntry, []byte, fileStat, string, error) {
	type result struct {
		e    MEntry
		data []byte
		st   fileStat
		id   string
	}
	if err := w.b.Spend(16); err != nil {
		return MEntry{}, nil, fileStat{}, "", err
	}
	beforeOpen(full)
	// The guarded function sets r.st once the file is open, so an
	// errChanged after that carries it.
	r, err := gitobj.GuardValue(w.b, func() (result, error) {
		var r result
		f, fi, err := gitobj.OpenRegular(full, false)
		if err != nil {
			if errors.Is(err, gitobj.ErrNotRegular) || errors.Is(err, syscall.ELOOP) {
				return r, fmt.Errorf("%w: no longer a regular file", errChanged)
			}
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				return r, fmt.Errorf("%w: removed before it could be opened", errChanged)
			}
			return r, err
		}
		defer f.Close()
		st := statOf(fi)
		r.st = st
		size := fi.Size()
		if err := w.b.Spend(size / 64); err != nil {
			return r, err
		}
		if testHookAfterOpen != nil {
			testHookAfterOpen(full)
		}
		h := sha256.New()
		var dst io.Writer = h
		var buf *bytes.Buffer
		if buffer && size <= w.retainMax {
			buf = bytes.NewBuffer(make([]byte, 0, size))
			dst = io.MultiWriter(h, buf)
		}
		var gh hash.Hash
		if idLen > 0 {
			if gh = sha1.New(); idLen == 64 {
				gh = sha256.New()
			}
			fmt.Fprintf(gh, "blob %d\x00", size)
			dst = io.MultiWriter(dst, gh)
		}
		n, err := io.Copy(dst, io.LimitReader(f, size+1))
		if err != nil {
			return r, err
		}
		if n != size {
			return r, fmt.Errorf("%w: its size changed while it was read", errChanged)
		}
		fi2, err := f.Stat()
		if err != nil {
			return r, err
		}
		if statOf(fi2) != st {
			return r, fmt.Errorf("%w: it was written while it was read (its stat changed)", errChanged)
		}
		r.e = MEntry{Type: TypeFile, Mode: modeOf(st.mode), Size: size}
		copy(r.e.Sum[:], h.Sum(nil))
		if buf != nil {
			r.data = buf.Bytes()
		}
		if gh != nil {
			r.id = hex.EncodeToString(gh.Sum(nil))
		}
		return r, nil
	})
	if err != nil {
		if errors.Is(err, errChanged) {
			return MEntry{}, nil, r.st, "", err // from the guarded function: r is its own
		}
		return MEntry{}, nil, fileStat{}, "", err
	}
	return r.e, r.data, r.st, r.id, nil
}

func modeOf(m fs.FileMode) Mode {
	switch {
	case m&fs.ModeSymlink != 0:
		return ModeSymlink
	case m&0o100 != 0:
		return ModeExec
	}
	return ModeFile
}

// metaEntry records a .git unit without reading a byte inside it (ruling
// B-d): its sum is of its type (directory, file, other) and the names,
// sizes and times of its Internals only, so
// that a changed hook or configuration makes the unit changed and names it
// as a hint, while nothing else inside .git is looked at. It is never
// parsed, never counted, and nothing about it makes the change set
// unreadable or torn.
func (w *walker) metaEntry(rel string) MEntry {
	h := sha256.New()
	if fi, err := diskguard.Lstat(w.abs(rel)); err == nil {
		h.Write([]byte(fi.Mode().Type().String()))
	}
	var n [8]byte
	for _, e := range Internals(w.b, w.abs(rel)) {
		binary.BigEndian.PutUint64(n[:], uint64(len(e.Path)))
		h.Write(n[:])
		h.Write([]byte(e.Path))
		binary.BigEndian.PutUint64(n[:], uint64(e.Size))
		h.Write(n[:])
		binary.BigEndian.PutUint64(n[:], uint64(e.MTime.UnixNano()))
		h.Write(n[:])
	}
	var sum Sum
	copy(sum[:], h.Sum(nil))
	return MEntry{Type: TypeRepoMeta, Sum: sum, Detail: "repository metadata"}
}

// drop forgets the bytes kept for p.
func (w *walker) drop(p string) {
	if b, ok := w.data[p]; ok {
		w.loaded -= int64(len(b))
		delete(w.data, p)
	}
	delete(w.over, p)
}

// pathless returns err without the file name: the reason alone, so that it
// is the same on every machine.
func pathless(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		if errors.Is(pe.Err, fs.ErrPermission) {
			return errors.New("permission denied")
		}
		return fmt.Errorf("%s: %v", pe.Op, pe.Err)
	}
	if errors.Is(err, syscall.EACCES) {
		return errors.New("permission denied")
	}
	return err
}
