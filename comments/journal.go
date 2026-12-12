package comments

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// Journal is the append-only store under a Book: a sequence of records, each
// one line of JSON without a newline in it.
type Journal interface {
	// Load returns the committed records in order.
	Load() ([][]byte, JournalReport, error)
	// Append commits one record. When it returns nil the record will be
	// returned by every later Load.
	Append(rec []byte) error
	// Rewrite replaces all records atomically: after a crash a Load
	// returns either the old records or the new ones.
	Rewrite(recs [][]byte) error
	Close() error
}

// JournalReport says what Load had to do to the stored bytes.
type JournalReport struct {
	// TornBytes is the size of an unterminated tail that was cut off: the
	// rest of an append that a crash interrupted.
	TornBytes int
}

// Locator decides where a workspace's sidecar lives. Whether that is the
// repository or a per-user directory is the owner's open question, so it is
// an option; PerUser is the default.
type Locator interface {
	Sidecar(workspaceRoot string) (string, error)
}

// PerUser keeps sidecars outside the repository, under Dir, in a directory
// named after the workspace's Canonical path, so that one directory has one
// sidecar (and one lock) however its path is spelled. An empty Dir means
// os.UserConfigDir()/kaagaz/comments.
type PerUser struct{ Dir string }

// Sidecar implements Locator.
func (p PerUser) Sidecar(root string) (string, error) {
	abs, err := Canonical(root)
	if err != nil {
		return "", err
	}
	return p.SidecarOf(abs)
}

// SidecarOf is the sidecar of the directory spelled canonical, taken to be
// spelled as Canonical spells it: nothing on disk is asked. Another
// spelling of the directory (another case) names a sidecar no workspace
// has, or one made when the directory was spelled that way: never another
// directory's.
func (p PerUser) SidecarOf(canonical string) (string, error) {
	abs := canonical
	dir := p.Dir
	if dir == "" {
		cfg, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(cfg, "kaagaz", "comments")
	}
	sum := sha256.Sum256([]byte(abs))
	base := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, filepath.Base(abs))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+"-"+base, "comments.jsonl"), nil
}

// InWorkspace keeps the sidecar in the workspace, at .kaagaz/comments.jsonl,
// where it can be shared through git.
type InWorkspace struct{}

// Sidecar implements Locator.
func (InWorkspace) Sidecar(root string) (string, error) {
	abs, err := Canonical(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(abs, ".kaagaz", "comments.jsonl"), nil
}

// OpenWorkspace opens the Book of the workspace at root, with its sidecar
// where loc says (nil means PerUser{}). If no sidecar exists yet at the
// current kaagaz location but a pre-rename doctalk sidecar exists (either
// os.UserConfigDir()/doctalk/comments for PerUser{} or .doctalk/comments.jsonl
// for InWorkspace{}), it is durably migrated before opening so comments and
// drafts are never silently lost (R84).
func OpenWorkspace(root string, loc Locator, opts Options) (*Book, error) {
	if loc == nil {
		loc = PerUser{}
	}
	name, err := loc.Sidecar(root)
	if err != nil {
		return nil, err
	}
	if oldName, err := legacySidecar(root, loc); err != nil {
		return nil, err
	} else if oldName != "" && oldName != name {
		if err := migrateLegacySidecar(name, oldName); err != nil {
			return nil, err
		}
	}
	j, err := OpenFileJournal(name, FileOptions{})
	if err != nil {
		return nil, err
	}
	b, err := OpenBook(j, opts)
	if err != nil {
		j.Close()
		return nil, err
	}
	return b, nil
}

// legacySidecar returns the pre-rename (doctalk) sidecar path for the default
// PerUser and InWorkspace locators, or "" when loc has no legacy counterpart.
func legacySidecar(root string, loc Locator) (string, error) {
	switch l := loc.(type) {
	case PerUser:
		if l.Dir != "" {
			return "", nil
		}
		cfg, err := os.UserConfigDir()
		if err != nil {
			return "", nil
		}
		return PerUser{Dir: filepath.Join(cfg, "doctalk", "comments")}.Sidecar(root)
	case *PerUser:
		if l == nil || l.Dir != "" {
			return "", nil
		}
		cfg, err := os.UserConfigDir()
		if err != nil {
			return "", nil
		}
		return PerUser{Dir: filepath.Join(cfg, "doctalk", "comments")}.Sidecar(root)
	case InWorkspace, *InWorkspace:
		abs, err := Canonical(root)
		if err != nil {
			return "", err
		}
		return filepath.Join(abs, ".doctalk", "comments.jsonl"), nil
	default:
		return "", nil
	}
}

// migrateLegacySidecar durably copies oldName to name when name does not yet
// exist (or is an empty 0-byte file left by an earlier pre-fix kaagaz run)
// and oldName has content. It locks both sidecars (returning ErrLocked if the
// legacy sidecar is open in another process), writes to a temporary file,
// fsyncs it, renames it into place, and syncs the destination directory.
func migrateLegacySidecar(name, oldName string) error {
	newInfo, newErr := diskguard.Stat(name)
	if newErr == nil && newInfo.Size() > 0 {
		return nil
	}
	if newErr != nil && !errors.Is(newErr, os.ErrNotExist) {
		return newErr
	}
	oldInfo, err := diskguard.Stat(oldName)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("comments: cannot read legacy sidecar %s: %w", oldName, err)
	}
	if oldInfo.IsDir() {
		return fmt.Errorf("comments: legacy sidecar %s is a directory", oldName)
	}
	if oldInfo.Size() == 0 && newErr == nil {
		return nil
	}

	fs := OS{}
	unlockOld, lerr := fs.Lock(oldName + ".lock")
	if lerr != nil {
		if errors.Is(lerr, ErrLocked) {
			return lerr
		}
		// If the legacy directory is read-only (EACCES/EROFS), no writer can
		// append to it either; allow read-only migration without creating a
		// lock file there.
		if !os.IsPermission(lerr) {
			return fmt.Errorf("comments: locking legacy sidecar %s: %w", oldName, lerr)
		}
	} else {
		defer unlockOld()
	}

	if err := mkdirDurable(fs, filepath.Dir(name)); err != nil {
		return err
	}
	unlockNew, err := fs.Lock(name + ".lock")
	if err != nil {
		return err
	}
	defer unlockNew()

	// Re-check under lock in case another process completed migration first.
	if ni, err := diskguard.Stat(name); err == nil && ni.Size() > 0 {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	data, err := diskguard.ReadFile(oldName)
	if err != nil {
		return fmt.Errorf("comments: reading legacy sidecar %s: %w", oldName, err)
	}

	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	tmpName := name + ".tmp-" + hex.EncodeToString(raw[:])
	tmp, err := fs.OpenAppend(tmpName, true, true)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		tmp.Close()
		fs.Remove(tmpName)
		return err
	}
	diskguard.Touch("write", tmpName)
	if n, err := tmp.Write(data); err != nil || n != len(data) {
		if err == nil {
			err = io.ErrShortWrite
		}
		return fail(err)
	}
	diskguard.Touch("fsync", tmpName)
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		fs.Remove(tmpName)
		return err
	}
	if err := fs.Rename(tmpName, name); err != nil {
		fs.Remove(tmpName)
		return err
	}
	return fs.SyncDir(filepath.Dir(name))
}

// FileOptions tunes a FileJournal.
type FileOptions struct {
	// NoSync skips fsync after each append. A crash of the machine can
	// then lose the latest records (a crash of the process cannot).
	NoSync bool
	// FS is the file system to use. Nil means OS{}.
	FS FS
}

// FileJournal is a Journal in one file, with a lock file beside it.
//
// It stops at the first failure it cannot undo: if an append fails and the
// file cannot be cut back to its previous size, every later Append and
// Rewrite returns ErrBroken until the journal is opened again, because the
// file may hold a record the caller was told had failed.
type FileJournal struct {
	mu     sync.Mutex
	name   string
	opts   FileOptions
	fs     FS
	f      File
	unlock func()
	size   int64
	loaded bool
	broken error
}

// ErrBroken reports a FileJournal that stopped after a failure it could not
// undo. Open it again to go on.
var ErrBroken = errors.New("comments: sidecar stopped after a failed write; reopen it")

// OpenFileJournal opens or creates the journal at name, creating its
// directory. It returns ErrLocked if another process has it open. Temporary
// files left by a Rewrite that a crash interrupted are removed.
func OpenFileJournal(name string, opts FileOptions) (*FileJournal, error) {
	fs := opts.FS
	if fs == nil {
		fs = OS{}
	}
	if err := mkdirDurable(fs, filepath.Dir(name)); err != nil {
		return nil, err
	}
	unlock, err := fs.Lock(name + ".lock")
	if err != nil {
		return nil, err
	}
	if stale, err := fs.Glob(name + ".tmp-*"); err == nil {
		for _, s := range stale {
			fs.Remove(s)
		}
	}
	_, statErr := fs.Stat(name)
	f, err := fs.OpenAppend(name, true, false)
	if err != nil {
		unlock()
		return nil, err
	}
	if errors.Is(statErr, os.ErrNotExist) {
		// A new file's own fsync does not make its name durable: until its
		// directory is synced a power loss can take the whole sidecar,
		// with every record later acknowledged in it.
		if err := fs.SyncDir(filepath.Dir(name)); err != nil {
			f.Close()
			unlock()
			return nil, err
		}
	}
	return &FileJournal{name: name, opts: opts, fs: fs, f: f, unlock: unlock}, nil
}

// mkdirDurable creates dir and its missing parents, and syncs the parent of
// each directory it created, so that the path to a new sidecar survives a
// power loss. Every place in this package that creates a name on disk makes
// it durable before reporting success: the sidecar (OpenFileJournal), its
// directories (here), and a Rewrite's rename (SyncDir after it). The lock
// file and Rewrite's temporary file are exempt: losing either loses nothing.
func mkdirDurable(fs FS, dir string) error {
	var made []string
	for d := dir; ; {
		if _, err := fs.Stat(d); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		made = append(made, d)
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
	}
	if err := fs.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for i := len(made) - 1; i >= 0; i-- {
		if err := fs.SyncDir(filepath.Dir(made[i])); err != nil {
			return err
		}
	}
	return nil
}

// Name returns the file's path.
func (j *FileJournal) Name() string { return j.name }

// Load implements Journal. It cuts an unterminated tail off the file.
// It reads the file afresh each time: a journal kept open across Books
// (embed's StateDir owner gives each Editor in turn the one descriptor)
// is loaded again by the next Book, and one stopped by ErrBroken goes on
// from what the file holds, as opening it again would.
func (j *FileJournal) Load() ([][]byte, JournalReport, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var rep JournalReport
	if j.f == nil {
		return nil, rep, ErrClosed
	}
	data, err := j.fs.ReadFile(j.name)
	if err != nil {
		return nil, rep, err
	}
	end := bytes.LastIndexByte(data, '\n') + 1
	if end < len(data) {
		rep.TornBytes = len(data) - end
		diskguard.Touch("truncate", j.name)
		if err := j.f.Truncate(int64(end)); err != nil {
			return nil, rep, fmt.Errorf("comments: cutting torn tail: %w", err)
		}
		diskguard.Touch("fsync", j.name)
		if err := j.f.Sync(); err != nil {
			return nil, rep, err
		}
		data = data[:end]
	}
	j.size = int64(end)
	j.loaded = true
	j.broken = nil
	return splitLines(data), rep, nil
}

func splitLines(data []byte) [][]byte {
	var recs [][]byte
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		if i > 0 {
			recs = append(recs, bytes.Clone(data[:i]))
		}
		data = data[i+1:]
	}
	return recs
}

// Append implements Journal: one write of the record and its newline, then
// fsync. If either fails the file is cut back to its previous size and the
// error returned; if that cannot be done either, the journal stops
// (ErrBroken).
//
// KNOWN EXCEPTION to R102 (ui/DECISIONS.md, "R102"), the second beside the
// review marks store: a comment made, edited or sent on the host's UI
// thread is appended and fsynced here, and the Book changes only if that
// worked (its durability contract). The guard sees these calls as allowed
// (diskguard.Allow); moving them off the thread is the state writer's job.
func (j *FileJournal) Append(rec []byte) (err error) {
	diskguard.Allow(func() { err = j.append(rec) })
	return err
}

func (j *FileJournal) append(rec []byte) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case j.f == nil:
		return ErrClosed
	case j.broken != nil:
		return j.broken
	case !j.loaded:
		return errors.New("comments: Append before Load")
	case bytes.IndexByte(rec, '\n') >= 0:
		return errors.New("comments: record contains a newline")
	}
	line := make([]byte, 0, len(rec)+1)
	line = append(append(line, rec...), '\n')
	diskguard.Touch("write", j.name) // a file opened earlier: a call all the same (R102)
	n, err := j.f.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	if err == nil && !j.opts.NoSync {
		diskguard.Touch("fsync", j.name)
		err = j.f.Sync()
	}
	if err != nil {
		diskguard.Touch("truncate", j.name)
		terr := j.f.Truncate(j.size)
		if terr == nil && !j.opts.NoSync {
			terr = j.f.Sync()
		}
		if terr != nil {
			j.broken = fmt.Errorf("%w (append: %v; undo: %v)", ErrBroken, err, terr)
		}
		return err
	}
	j.size += int64(len(line))
	return nil
}

// Rewrite implements Journal. The new content is written to a temporary
// file opened for appending, fsynced, and renamed over the journal; the
// journal then goes on appending through that same open file, so there is no
// moment at which appends could go to a file that is no longer the journal.
func (j *FileJournal) Rewrite(recs [][]byte) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case j.f == nil:
		return ErrClosed
	case j.broken != nil:
		return j.broken
	}
	var buf bytes.Buffer
	for _, r := range recs {
		if bytes.IndexByte(r, '\n') >= 0 {
			return errors.New("comments: record contains a newline")
		}
		buf.Write(r)
		buf.WriteByte('\n')
	}
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	tmpName := j.name + ".tmp-" + hex.EncodeToString(raw[:])
	tmp, err := j.fs.OpenAppend(tmpName, true, true)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		tmp.Close()
		j.fs.Remove(tmpName)
		return err
	}
	diskguard.Touch("write", tmpName)
	if n, err := tmp.Write(buf.Bytes()); err != nil || n != buf.Len() {
		if err == nil {
			err = io.ErrShortWrite
		}
		return fail(err)
	}
	diskguard.Touch("fsync", tmpName)
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := j.fs.Rename(tmpName, j.name); err != nil {
		return fail(err)
	}
	j.f.Close()
	j.f = tmp
	j.size = int64(buf.Len())
	j.loaded = true
	// The rename is done; whether it is durable yet does not change what
	// the journal holds, so a failure here is reported but nothing is undone.
	return j.fs.SyncDir(filepath.Dir(j.name))
}

// Close implements Journal and releases the lock.
func (j *FileJournal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		return nil
	}
	err := j.f.Close()
	j.f = nil
	j.unlock()
	return err
}

// MemJournal is a Journal in memory, for tests and for running without a
// sidecar. FailAppend, if set, is consulted before each Append and Rewrite;
// a non-nil result is returned and nothing is stored.
type MemJournal struct {
	mu         sync.Mutex
	recs       [][]byte
	FailAppend func(rec []byte) error
}

// Load implements Journal.
func (m *MemJournal) Load() ([][]byte, JournalReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([][]byte, len(m.recs))
	for i, r := range m.recs {
		out[i] = bytes.Clone(r)
	}
	return out, JournalReport{}, nil
}

// Append implements Journal.
func (m *MemJournal) Append(rec []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FailAppend != nil {
		if err := m.FailAppend(rec); err != nil {
			return err
		}
	}
	m.recs = append(m.recs, bytes.Clone(rec))
	return nil
}

// Rewrite implements Journal.
func (m *MemJournal) Rewrite(recs [][]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FailAppend != nil {
		if err := m.FailAppend(nil); err != nil {
			return err
		}
	}
	m.recs = m.recs[:0:0]
	for _, r := range recs {
		m.recs = append(m.recs, bytes.Clone(r))
	}
	return nil
}

// Close implements Journal.
func (m *MemJournal) Close() error { return nil }

// Len returns the number of records.
func (m *MemJournal) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.recs)
}
