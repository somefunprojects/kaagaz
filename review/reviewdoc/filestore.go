package reviewdoc

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Errors of FileStore.
var (
	// ErrCorruptStore: the file is not a mark file this package wrote.
	// It is never read as "no marks".
	ErrCorruptStore = errors.New("reviewdoc: mark file is corrupt")
	// ErrNewerStore: the file was written by a later version.
	ErrNewerStore = errors.New("reviewdoc: mark file was written by a newer version of kaagaz")
)

const (
	storeFormat  = "kaagaz-review-marks"
	storeVersion = 1
	// storeVersionUnread was written, from ruling R55 until R115, when a
	// mark was "marked, not read" (the field unread). It is still read: a
	// tick is a tick (R115), so such a mark is read as any other, and the
	// next write is version 1 without the field.
	storeVersionUnread = 2
	// maxStoreBytes bounds a mark file: a larger one is an error, never
	// read in part. 20,000 marks take about 10 MB.
	maxStoreBytes = 1 << 30
)

// FileStore is a Store in one JSON file, for every scope. A change (Put,
// PutAll, Delete) is taken in memory and returns at once, touching no
// disk: a writer of the file's own writes it behind, on a goroutine of its
// own (internal/safego), and writes the changes queued meanwhile together.
// Each write reads the file, applies the changes in the order they were
// made and replaces the file atomically (a temporary file in the same
// directory, synced, renamed): the file is always one whole version, and
// its marks are always some prefix of the changes made, never a reordering
// or a mix. A write that fails keeps its changes queued, first, for the
// next write (no later change is written without them); Failure says it
// once. Marks reads the file and applies the changes not yet written.
//
// Every FileStore of one path in this process shares that path's writer,
// so a store made again on the path (Sleep, then New) queues behind the
// changes of the one before. Two processes writing the same file can lose
// one another's change (the last rename wins), never corrupt it.
//
// The writer reads and writes through a handle of the file's folder
// (os.Root), opened when the writer is made: a folder removed and made
// again at that path is another folder, with a writer of its own, and a
// late write of the old writer never lands in it.
//
// The file must be where the machine under review cannot write.
type FileStore struct {
	path string
	w    *storeWriter
	// root and name: the writer's own store reads and writes name in the
	// folder root holds; nil root, by path (no folder handle here). A
	// writer that follows its path swaps root (refollow).
	root atomic.Pointer[os.Root]
	name string
}

// OpenFileStore returns the store in the file at path, which need not
// exist yet. It makes the file's folder if it is missing, then spells the
// path once as the disk holds it (comments.Canonical: symbolic links
// followed, each name as its parent lists it, so another case or Unicode
// form of one folder is one file) and takes that file's one writer. It
// touches the disk: call it off the UI thread (ui's OpenLoop, embed's
// load do). The error is the folder's: the caller keeps marks in memory
// and says so in one line. A symbolic link re-pointed later is not
// followed (manager's ruling): the store keeps the file it resolved.
func OpenFileStore(path string) (*FileStore, error) {
	abs, err := diskguard.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := diskguard.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return nil, err
	}
	dir, err := comments.Canonical(filepath.Dir(abs))
	if err != nil {
		return nil, err
	}
	return storeAt(path, filepath.Join(dir, filepath.Base(abs)), nil), nil
}

// storeAt is the store of path, written at resolved (the path the writer
// reads and writes, if it is the first of its file), its writer keyed by
// the folder's identity (rootKey), else by resolved. root, if not nil, is
// the folder's handle (the store takes it, and the writer stays with that
// folder); else one is opened here (and the writer follows the path: a
// folder made again there, with no writer of its own, is written next).
func storeAt(path, resolved string, root *os.Root) *FileStore {
	pinned := root != nil
	if root == nil {
		diskguard.Touch("open", filepath.Dir(resolved))
		root, _ = os.OpenRoot(filepath.Dir(resolved)) // nil: written by path
	}
	key, ok := rootKey(root, filepath.Base(resolved))
	if !ok {
		key = resolved
		if root != nil {
			root.Close()
			root = nil
		}
	}
	w := writerOf(key, resolved, root, pinned)
	w.mu.Lock()
	w.names[path], w.names[resolved] = true, true
	w.mu.Unlock()
	return &FileStore{path: path, w: w}
}

// OpenRootFileStore is the store in the file at path, whose folder root
// holds (embed's StateDir owner gives a handle of its own folder). The
// store takes root. It lists nothing.
func OpenRootFileStore(root *os.Root, path string) *FileStore {
	return storeAt(path, filepath.Clean(path), root)
}

// MoveAside renames the file to name in its folder (a file that cannot be
// read is kept aside, never overwritten), through the writer's folder
// handle.
func (s *FileStore) MoveAside(name string) error {
	st := s.w.store
	root := st.root.Load()
	if root == nil {
		return diskguard.Rename(st.path, filepath.Join(filepath.Dir(st.path), name))
	}
	diskguard.Touch("rename", st.path)
	return root.Rename(st.name, name)
}

// OpenResolvedFileStore is the store in the file at path, whose folder the
// caller has made and resolved (embed's StateDir: changeset.RealPath). It
// makes no folder and lists none: one Stat of the folder for its identity
// (rootKey), so it may run on a host's thread (embed's New, R102), and a
// store of the same folder by any spelling shares its writer.
func OpenResolvedFileStore(path string) *FileStore {
	return storeAt(path, filepath.Clean(path), nil)
}

// NewFileStore is OpenFileStore for callers that need no error: when the
// folder cannot be made or spelled, the store is the path's own (its
// writes fail, said by Failure and Flush).
func NewFileStore(path string) *FileStore {
	if s, err := OpenFileStore(path); err == nil {
		return s
	}
	return storeAt(path, filepath.Clean(path), nil)
}

// storeWriters is the writer of each path a FileStore was made for in this
// process; a writer is kept for the process's life (one small struct per
// path; its goroutine runs only while changes wait).
var storeWriters struct {
	mu sync.Mutex
	m  map[string]*storeWriter
}

// writerOf is the writer of the file whose identity is key (rootKey),
// written at path (through root, if not nil) when it is made by this call.
// A writer whose folder was removed is another folder's: it is replaced
// (it goes on writing into its own folder, never this one), so a folder
// made again with the same identity (an inode reused) gets a writer of
// its own. root is taken: closed if the writer had one already. pinned:
// the writer stays with its folder from now (never follows the path).
func writerOf(key, path string, root *os.Root, pinned bool) *storeWriter {
	storeWriters.mu.Lock()
	defer storeWriters.mu.Unlock()
	if storeWriters.m == nil {
		storeWriters.m = map[string]*storeWriter{}
	}
	w := storeWriters.m[key]
	if w != nil && w.gone() {
		w = nil
	}
	if w == nil {
		w = &storeWriter{store: &FileStore{path: path, name: filepath.Base(path)}, changed: make(chan struct{}),
			wake: map[int64]func(){}, names: map[string]bool{path: true}, key: key, follow: !pinned}
		w.store.root.Store(root)
		storeWriters.m[key] = w
		return w
	}
	if root != nil {
		root.Close()
	}
	if pinned {
		w.mu.Lock()
		w.follow = false
		w.mu.Unlock()
	}
	return w
}

// gone reports whether w's folder was removed (folderGone).
func (w *storeWriter) gone() bool {
	r := w.store.root.Load()
	return r != nil && folderGone(r)
}

// refollow moves a writer that follows its path (not pinned) to the
// folder now at that path when it is another one than the writer's (the
// folder removed and made again), unless that folder has a writer of its
// own: then this one stays with its old folder (its writes fail there,
// said by Failure). On the writer's goroutine, before each write, and
// again after a failed one (the folder made again while it ran): moved
// says it moved, and the write is tried once more.
func (w *storeWriter) refollow() (moved bool) {
	w.mu.Lock()
	follow, key := w.follow, w.key
	w.mu.Unlock()
	cur := w.store.root.Load()
	if !follow || cur == nil {
		return false
	}
	dir := filepath.Dir(w.store.path)
	pf, err := diskguard.Stat(dir)
	if err != nil {
		return false // nothing there: the write fails in the old folder
	}
	if cf, err := cur.Stat("."); err == nil && sameFolder(cf, pf) {
		return false
	}
	diskguard.Touch("open", dir)
	nr, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	nk, ok := rootKey(nr, w.store.name)
	if !ok {
		nr.Close()
		return false
	}
	storeWriters.mu.Lock()
	defer storeWriters.mu.Unlock()
	if o := storeWriters.m[nk]; o != nil && o != w && !o.gone() {
		nr.Close()
		return false
	}
	if storeWriters.m[key] == w {
		delete(storeWriters.m, key)
	}
	storeWriters.m[nk] = w
	w.mu.Lock()
	w.key = nk
	w.mu.Unlock()
	w.store.root.Store(nr) // the old handle is left open: a Marks may be reading through it
	return true
}

// wakeIDs numbers OnFailure's registrations.
var wakeIDs atomic.Int64

// storeChange is one change of a FileStore: marks put, one removed, or
// matching-digest copies in other scopes removed.
type storeChange struct {
	put              []Mark
	scope            string
	content          ContentID
	delOtherDigest   bool
	old, new         Digest
	oldPath, newPath string
}

func (c storeChange) apply(all []Mark) []Mark {
	if c.put != nil {
		return putMarks(all, c.put)
	}
	if c.delOtherDigest {
		return deleteOtherScopesByDigest(all, c.scope, c.old, c.new, c.oldPath, c.newPath)
	}
	return deleteMark(all, c.scope, c.content)
}

// storeWriter writes one path's changes behind its stores' callers.
type storeWriter struct {
	store *FileStore // for read and write

	mu sync.Mutex
	// queue: changes not yet taken by a write; taking: those the write
	// under way holds. A failed write puts them back first.
	queue, taking []storeChange
	running       bool
	// tries counts writes ended (written or failed), for Flush; starts
	// counts writes begun, for Marks (a read with no write begun meanwhile
	// sees the file before or after the write it knows of).
	tries, starts uint64
	// failed is the last write's error while writes fail; told: Failure
	// said it already.
	failed error
	told   bool
	// changed is closed and replaced whenever a write ends.
	changed chan struct{}
	// wake: called (without mu) when a run of failing writes begins, so
	// the UI says it without waiting for a key (OnFailure).
	wake map[int64]func()
	// names: every spelling of the file its stores were made with, and
	// the key (the write hook sees each).
	names map[string]bool
	// key: the writer's entry in storeWriters; follow: it follows its path
	// into a folder made again there (refollow), unless a store was made
	// on a folder handle (pinned).
	key    string
	follow bool
}

// final is w (a store's writer is fixed when it is made; kept for a
// reviewer test that asks for it).
func (w *storeWriter) final() *storeWriter { return w }

// storeWriteHook, if set, runs before each write of a FileStore's file, on
// the writer's goroutine, with the file's lock held (tests: a slow, stuck
// or full disk); an error it returns is the write's.
var storeWriteHook atomic.Pointer[func(path string) error]

// storeReadHook, if set, runs in Marks just before ("before") and after
// ("after") its read of the file (tests: a write landing during a read).
var storeReadHook atomic.Pointer[func(path, when string)]

func readHook(path, when string) {
	if h := storeReadHook.Load(); h != nil {
		(*h)(path, when)
	}
}

// queueChange takes c and starts the writer if it is not running.
func (w *storeWriter) queueChange(c storeChange) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.queue = append(w.queue, c)
	w.startLocked()
}

func (w *storeWriter) startLocked() {
	if w.running || len(w.queue) == 0 {
		return
	}
	w.running = true
	safego.Go("review marks writer", safego.Unowned, w.run) // shared code: reported to every live editor (R100)
}

// run writes until nothing is queued, or until a write fails.
func (w *storeWriter) run() {
	for {
		w.mu.Lock()
		if len(w.queue) == 0 {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.taking, w.queue = w.queue, nil
		w.starts++
		taking := w.taking
		w.mu.Unlock()

		err := w.write(taking)
		w.mu.Lock()
		w.tries++
		var wake []func()
		if err != nil {
			w.queue = append(w.taking, w.queue...)
			if w.failed == nil {
				w.told = false
				for _, fn := range w.wake {
					wake = append(wake, fn)
				}
			}
			w.failed = err
		} else {
			w.failed, w.told = nil, false
		}
		w.taking = nil
		close(w.changed)
		w.changed = make(chan struct{})
		if err != nil {
			w.running = false // tried again at the next change, or Flush
		}
		w.mu.Unlock()
		for _, fn := range wake {
			fn()
		}
		if err != nil {
			return
		}
	}
}

// write applies cs to the file as it is now, in one replacement.
func (w *storeWriter) write(cs []storeChange) (err error) {
	defer func() {
		if p := recover(); p != nil {
			// reported once, as every goroutine of shared code is (R100), and
			// the write fails: its changes stay queued
			safego.Unowned("review marks writer", p, debug.Stack())
			err = fmt.Errorf("internal error writing the marks: %v", p)
		}
	}()
	if h := storeWriteHook.Load(); h != nil {
		w.mu.Lock()
		names := slices.Sorted(maps.Keys(w.names))
		w.mu.Unlock()
		for _, n := range names { // every name of the file: a stuck disk is stuck by any
			if err := (*h)(n); err != nil {
				return err
			}
		}
	}
	w.refollow()
	if err := w.apply(cs); err == nil || !w.refollow() {
		return err
	}
	return w.apply(cs)
}

// apply is one try of write: the file read, cs applied, replaced.
func (w *storeWriter) apply(cs []storeChange) error {
	all, err := w.store.read()
	if err != nil {
		return err
	}
	changed := false
	for _, c := range cs {
		n := len(all)
		all = c.apply(all)
		changed = changed || c.put != nil || len(all) != n
	}
	if !changed {
		return nil // removals of marks that are not there: the file stays
	}
	return w.store.write(all)
}

// pendingLocked is a copy of the changes not yet on disk, in order (the
// write under way's first).
func (w *storeWriter) pendingLocked() []storeChange {
	return append(slices.Clone(w.taking), w.queue...)
}

// ErrMarksNotWritten: Flush gave up, or the last write failed; it says how
// many changes of the person's marks are not in the file. They stay in
// memory, and in the queue while the process runs.
var ErrMarksNotWritten = errors.New("reviewdoc: review marks not written")

// Flush waits until every change made so far is in the file, at most
// wait. It starts a write for changes a failed write left. It returns nil
// once they are written; ErrMarksNotWritten, wrapped with the count and
// the reason, when a write failed or wait ran out (the writer goes on:
// they are written if the disk answers while the process runs).
func (s *FileStore) Flush(wait time.Duration) error {
	w := s.w
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	w.mu.Lock()
	defer w.mu.Unlock()
	start := w.tries
	w.startLocked()
	for {
		n := len(w.taking) + len(w.queue)
		if n == 0 {
			return nil
		}
		if !w.running && w.tries > start && w.failed != nil {
			return fmt.Errorf("%w: %d changes not in %s: %w", ErrMarksNotWritten, n, filepath.Base(s.path), w.failed)
		}
		ch := w.changed
		w.mu.Unlock()
		select {
		case <-ch:
			w.mu.Lock()
		case <-deadline.C:
			w.mu.Lock()
			n = len(w.taking) + len(w.queue)
			if n == 0 {
				return nil
			}
			if w.failed != nil {
				return fmt.Errorf("%w: %d changes not in %s after %v (tried again while the editor's process runs): %w",
					ErrMarksNotWritten, n, filepath.Base(s.path), wait, w.failed)
			}
			return fmt.Errorf("%w: %d changes not in %s after %v: the disk did not answer (written if it does while the editor's process runs)",
				ErrMarksNotWritten, n, filepath.Base(s.path), wait)
		}
	}
}

// Unwritten is a look, with no wait and no write started (Flush starts
// one for changes a failed write left): ErrMarksNotWritten with the count
// of changes made so far not in the file yet, and the last failure if
// there is one; nil if every change is written.
func (s *FileStore) Unwritten() error {
	w := s.w
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(w.taking) + len(w.queue)
	switch {
	case n == 0:
		return nil
	case w.failed != nil:
		return fmt.Errorf("%w: %d changes not in %s (tried again while the editor's process runs): %w", ErrMarksNotWritten, n, filepath.Base(s.path), w.failed)
	}
	return fmt.Errorf("%w: %d changes not in %s yet (written by the file's writer while the editor's process runs)", ErrMarksNotWritten, n, filepath.Base(s.path))
}

// OnFailure calls fn, on the writer's goroutine and with no lock held,
// each time a run of failing writes begins (Failure has one to say);
// stop ends it. fn must not block (a UI's wake).
func (s *FileStore) OnFailure(fn func()) (stop func()) {
	id := wakeIDs.Add(1)
	w := s.w
	w.mu.Lock()
	w.wake[id] = fn
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		delete(w.wake, id)
		w.mu.Unlock()
	}
}

// Failure is the error of the write that failed since Failure last said
// one, once per run of failing writes; nil otherwise. The marks stay in
// memory, queued for the next write. It touches no disk.
func (s *FileStore) Failure() error {
	w := s.w
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed == nil || w.told {
		return nil
	}
	w.told = true
	return fmt.Errorf("%w: %d changes not in %s: %w", ErrMarksNotWritten, len(w.taking)+len(w.queue), filepath.Base(s.path), w.failed)
}

type storeJSON struct {
	Format  string     `json:"format"`
	Version int        `json:"version"`
	Marks   []markJSON `json:"marks"`
}

type markJSON struct {
	Scope   textJSON  `json:"scope"`
	Content string    `json:"content"`
	Old     string    `json:"old"`
	New     string    `json:"new"`
	Title   textJSON  `json:"title"`
	Place   placeJSON `json:"place"`
	At      time.Time `json:"at"`
	// Repeat is absent for a mark that was not recorded on a folded member.
	Repeat string `json:"repeat,omitempty"`
	// Unread is only read (storeVersionUnread files): ignored, never
	// written (R115).
	Unread bool `json:"unread,omitempty"`
}

type placeJSON struct {
	OldPath textJSON `json:"old_path"`
	NewPath textJSON `json:"new_path"`
	Kind    uint8    `json:"kind"`
	Hunks   bool     `json:"hunks"`
	Start   int      `json:"start"`
	End     int      `json:"end"`
}

// textJSON is a string that may not be valid UTF-8 (a path): valid text is
// a JSON string, anything else {"base64": "..."}.
type textJSON string

func (t textJSON) MarshalJSON() ([]byte, error) {
	if utf8.ValidString(string(t)) {
		return json.Marshal(string(t))
	}
	return json.Marshal(map[string]string{"base64": base64.StdEncoding.EncodeToString([]byte(t))})
}

func (t *textJSON) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*t = textJSON(s)
		return nil
	}
	var m struct {
		Base64 *string `json:"base64"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil || m.Base64 == nil {
		return errors.New("neither a string nor a base64 object")
	}
	raw, err := base64.StdEncoding.DecodeString(*m.Base64)
	if err != nil {
		return err
	}
	*t = textJSON(raw)
	return nil
}

func hex32(s string) (out [32]byte, err error) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		return out, fmt.Errorf("%q is not a 32-byte hex value", s)
	}
	copy(out[:], b)
	return out, nil
}

func (s *FileStore) read() ([]Mark, error) {
	// The repository's one way to read a file (gitobj.ReadRegular): a
	// FIFO, device or socket at the path (or behind a symlink) is refused
	// on a non-blocking open instead of blocking, with the store lock
	// held, forever; a read that does not return in time is an error.
	var data []byte
	var err error
	if root := s.root.Load(); root != nil {
		data, err = gitobj.ReadRegularIn(nil, root, s.name, maxStoreBytes)
	} else {
		data, err = gitobj.ReadRegular(nil, s.path, maxStoreBytes, true)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f storeJSON
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		// A newer version may have fields this one does not know.
		var v struct {
			Format  string `json:"format"`
			Version int    `json:"version"`
		}
		if json.Unmarshal(data, &v) == nil && v.Format == storeFormat && v.Version > storeVersionUnread {
			return nil, fmt.Errorf("%w: %s has version %d", ErrNewerStore, s.path, v.Version)
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrCorruptStore, s.path, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%w: %s: data after the document", ErrCorruptStore, s.path)
	}
	if f.Format != storeFormat {
		return nil, fmt.Errorf("%w: %s: format %q", ErrCorruptStore, s.path, f.Format)
	}
	if f.Version > storeVersionUnread {
		return nil, fmt.Errorf("%w: %s has version %d", ErrNewerStore, s.path, f.Version)
	}
	if f.Version != storeVersion && f.Version != storeVersionUnread {
		return nil, fmt.Errorf("%w: %s: version %d", ErrCorruptStore, s.path, f.Version)
	}
	marks := make([]Mark, 0, len(f.Marks))
	for i, j := range f.Marks {
		c, err1 := hex32(j.Content)
		o, err2 := hex32(j.Old)
		n, err3 := hex32(j.New)
		if err := errors.Join(err1, err2, err3); err != nil {
			return nil, fmt.Errorf("%w: %s: mark %d: %v", ErrCorruptStore, s.path, i, err)
		}
		var rep ContentID
		if j.Repeat != "" {
			if rep, err = hex32(j.Repeat); err != nil {
				return nil, fmt.Errorf("%w: %s: mark %d: %v", ErrCorruptStore, s.path, i, err)
			}
		}
		marks = append(marks, Mark{
			Scope: string(j.Scope), Content: c, Old: o, New: n, Title: string(j.Title), At: j.At, Repeat: rep,
			Place: Place{OldPath: string(j.Place.OldPath), NewPath: string(j.Place.NewPath),
				Kind: changeset.Kind(j.Place.Kind), Hunks: j.Place.Hunks, Start: j.Place.Start, End: j.Place.End},
		})
	}
	return marks, nil
}

func (s *FileStore) write(marks []Mark) error {
	marks = slices.Clone(marks)
	slices.SortStableFunc(marks, func(a, b Mark) int {
		if a.Scope != b.Scope {
			if a.Scope < b.Scope {
				return -1
			}
			return 1
		}
		return bytes.Compare(a.Content[:], b.Content[:])
	})
	f := storeJSON{Format: storeFormat, Version: storeVersion, Marks: []markJSON{}}
	for _, m := range marks {
		rep := ""
		if m.Repeat != (ContentID{}) {
			rep = m.Repeat.String()
		}
		f.Marks = append(f.Marks, markJSON{
			Scope: textJSON(m.Scope), Content: m.Content.String(), Old: m.Old.String(), New: m.New.String(),
			Title: textJSON(m.Title), At: m.At.UTC(), Repeat: rep,
			Place: placeJSON{OldPath: textJSON(m.Place.OldPath), NewPath: textJSON(m.Place.NewPath),
				Kind: uint8(m.Place.Kind), Hunks: m.Place.Hunks, Start: m.Place.Start, End: m.Place.End},
		})
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return s.writeFile(data)
}

func (s *FileStore) writeFile(data []byte) error {
	if root := s.root.Load(); root != nil {
		return s.writeIn(root, data)
	}
	tmp, err := diskguard.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".tmp*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = diskguard.Rename(tmp.Name(), s.path)
	}
	if err != nil {
		diskguard.Remove(tmp.Name())
	}
	return err
}

// writeIn is writeFile through the folder's handle: in the folder the
// writer was made for, never one made later at its path.
func (s *FileStore) writeIn(root *os.Root, data []byte) error {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	tmp := s.name + ".tmp" + hex.EncodeToString(raw[:])
	diskguard.Touch("create", s.path)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, s.name)
	}
	if err != nil {
		root.Remove(tmp)
	}
	return err
}

// Marks reads the file and applies the changes not yet in it: every mark
// of scope made so far. It reads the disk (gitobj.ReadRegular: refused for
// a FIFO, bounded in time), never waits for a write under way (a write
// stuck on the disk holds no lock Marks needs), and reads again when a
// write began during its read.
func (s *FileStore) allMarks() ([]Mark, error) {
	var all []Mark
	for try := 0; ; try++ {
		// The file the writer writes (the one the store resolved: the
		// manager's ruling on symlinks), not the store's own spelling.
		w := s.w
		w.mu.Lock()
		began, pending := w.starts, w.pendingLocked()
		w.mu.Unlock()
		var err error
		readHook(s.path, "before")
		if all, err = w.store.read(); err != nil {
			return nil, err
		}
		readHook(s.path, "after")
		w.mu.Lock()
		same := w.starts == began
		w.mu.Unlock()
		// With no write begun meanwhile, the file is as it was before the
		// write under way (if any) or after it: that write's changes are
		// the first of pending, so applying pending again is the same.
		if same {
			for _, c := range pending {
				all = c.apply(all)
			}
			return all, nil
		}
		if try == 20 {
			return nil, fmt.Errorf("reviewdoc: %s: the marks changed during 20 reads in a row", filepath.Base(s.path))
		}
	}
}

func (s *FileStore) Marks(scope string) ([]Mark, error) {
	all, err := s.allMarks()
	if err != nil {
		return nil, err
	}
	var out []Mark
	for _, m := range all {
		if m.Scope == scope {
			out = append(out, m)
		}
	}
	return out, nil
}

// RecentScope returns the scope whose marks were written most recently (by Mark.At).
func (s *FileStore) RecentScope() (string, error) {
	all, err := s.allMarks()
	if err != nil {
		return "", err
	}
	return recentScope(all), nil
}

// Put records m, as PutAll.
func (s *FileStore) Put(m Mark) error { return s.PutAll([]Mark{m}) }

// PutAll records each of ms as Put does, in one change (BatchStore). It
// touches no disk: the writer writes it behind (R102).
func (s *FileStore) PutAll(ms []Mark) error {
	if len(ms) == 0 {
		return nil
	}
	s.w.queueChange(storeChange{put: slices.Clone(ms)})
	return nil
}

// Delete takes a mark back. It touches no disk: the writer writes it
// behind (R102).
func (s *FileStore) Delete(scope string, content ContentID) error {
	s.w.queueChange(storeChange{scope: scope, content: content})
	return nil
}

// DeleteOtherScopesByDigest removes matching non-fold marks in every scope
// other than exceptScope (OtherScopeDigestDeleter). It touches no disk: the
// writer writes it behind (R102).
func (s *FileStore) DeleteOtherScopesByDigest(exceptScope string, old, new Digest, oldPath, newPath string) error {
	s.w.queueChange(storeChange{
		scope:          exceptScope,
		delOtherDigest: true,
		old:            old,
		new:            new,
		oldPath:        oldPath,
		newPath:        newPath,
	})
	return nil
}
