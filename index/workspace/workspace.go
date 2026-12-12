// Package workspace is one worktree as the search layer sees it: its
// identity, the boundary walk and the manifest path -> blob, refreshed by a
// stat sweep before each query (note 11, "Search and references", R38).
//
// A workspace is exactly one worktree root. The walk never follows a
// symlink and never enters a directory, other than the root, that holds an
// entry named ".git" in any case and of any type: nested and linked
// worktrees and nested clones are other workspaces. Files git ignores
// (the tree's .gitignore files, the repository's info/exclude, the user's
// core.excludesFile, matched with core.ignorecase) are not searched (and
// counted). No git process is run; the .git file or directory of the root
// and the configuration files are read directly (changeset.IgnoreRules).
//
// A folder outside any git worktree (OpenFolder) is walked the same way,
// with no .git, no registry and no ignore files: names starting with "."
// and directories named node_modules are skipped, and the walk is capped
// (FolderLimits). Quick open and search use it; nothing of git does.
//
// Stat is a hint for search only: a file whose size, mtime, ctime, inode or
// device changed is re-read and re-hashed; the rest keep their blob.
// Callers re-check a shown hit against the file's current bytes.
package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// ID is a workspace's identity. The same root reached by two spellings
// (case, symlinks) has one ID; a worktree moved elsewhere is a new ID.
type ID struct {
	Root     string // realpath of the worktree's top, in the file system's own case
	Dev, Ino uint64 // of Root
	GitDir   string // realpath; .git/worktrees/<name> for a linked worktree
	Common   string // realpath of git's common directory: the repository; keys the index's facts Store
	// Folder: opened by OpenFolder, no git at or above Root; GitDir and
	// Common are "".
	Folder bool
}

// Blob is the SHA-256 of a file's bytes (R22.4).
type Blob [32]byte

func (b Blob) String() string { return fmt.Sprintf("%x", b[:]) }

// Skipped says what the walk did not search.
type Skipped struct {
	NestedRoots []string // directories holding a .git, not entered (slash, relative to Root)
	Symlinks    []string // not followed, file or directory
	Ignored     int      // files and directories git's ignore rules ignore: .gitignore files, info/exclude, core.excludesFile (a directory counts once)
	Special     int      // FIFOs, sockets, devices
	Unreadable  int      // could not be listed, opened or read
	TooLarge    []string // larger than MaxFile
	// A folder's walk only (OpenFolder):
	Hidden  int    // entries named ".*", and directories named node_modules (a directory counts once)
	TooDeep int    // directories below FolderLimits.Depth, not entered
	Cut     string // why the walk stopped early (a cap), "" it did not: files past it are not listed
	// IgnoreNotes: git's ignore sources that could not be read (an
	// unreadable core.excludesFile, a malformed configuration), one line
	// each; what they would have ignored is searched.
	IgnoreNotes []string
	// Collapsed: a worktree's folders holding more than CollapseOver
	// untracked files (and more untracked than tracked), sorted: each is
	// one entry; its untracked files are not listed or searched until it
	// is opened (Workspace.OpenCollapsed). CollapseNote: why none could be
	// decided ("" none needed deciding, or they were).
	Collapsed    []Folder
	CollapseNote string
}

// Short is what a walk did not list or could not decide, in one line (""
// nothing a person needs told): the cap that cut a folder's walk,
// directories too deep, ignore sources that could not be read, and the
// untracked folders collapsed (or why none could be).
func (s Skipped) Short() string {
	var parts []string
	if s.Cut != "" {
		parts = append(parts, s.Cut)
	}
	if s.TooDeep > 0 {
		parts = append(parts, fmt.Sprintf("%d directories deeper than %d levels not listed", s.TooDeep, FolderLimits.Depth))
	}
	parts = append(parts, s.IgnoreNotes...)
	if l := collapsedLine(s.Collapsed); l != "" {
		parts = append(parts, l)
	}
	if s.CollapseNote != "" {
		parts = append(parts, s.CollapseNote)
	}
	return strings.Join(parts, "; ")
}

// Snapshot is an immutable view of the manifest after a refresh. Its paths
// are all under its own root; queries take nothing else. Nothing a snapshot
// holds is written after Refresh returns it: every refresh builds new maps
// (the workspace's working state never aliases a returned snapshot's), so
// any number of readers may use an old snapshot while later refreshes run.
type Snapshot struct {
	ID      ID
	Files   map[string]Blob // slash paths relative to Root
	Checked time.Time       // "checked by stat at"
	Skipped Skipped
	content map[Blob]*blob    // shared process-wide by hash (blobstore.go)
	dirs    map[string]dirRec // every directory the walk listed, nested roots included
	reg     registry          // the worktree registry as the walk read it
	ignored map[string]bool   // files (false) and directories (true) the walk skipped as gitignored
}

// Ignored reports whether the walk skipped p (slash, relative to the root)
// or a directory above it because git's ignore rules ignore it.
// It says nothing about nested worktrees or symlinks below an ignored
// directory: the walk did not look there (index/lookup checks those).
func (s *Snapshot) Ignored(p string) bool {
	for {
		if _, ok := s.ignored[p]; ok {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			return false
		}
		p = p[:i]
	}
}

// IgnoredPaths returns the files and the directories the walk skipped as
// gitignored (slash, relative to the root), sorted. The directories were not
// entered.
func (s *Snapshot) IgnoredPaths() (files, dirs []string) {
	for _, p := range slices.Sorted(maps.Keys(s.ignored)) {
		if s.ignored[p] {
			dirs = append(dirs, p)
		} else {
			files = append(files, p)
		}
	}
	return files, dirs
}

// dirRec is a directory as the walk listed it: its stat key taken before the
// listing (the hint that the listing is unchanged), and whether it held a
// .git (a nested root, not entered).
type dirRec struct {
	key    statKey
	racy   bool // modified too close to the walk: the key proves nothing
	nested bool
}

// Paths returns the snapshot's paths, sorted.
func (s *Snapshot) Paths() []string {
	out := make([]string, 0, len(s.Files))
	for p := range s.Files {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Content returns the bytes the snapshot hashed for p. They are read-only
// and shared with every workspace in the process holding the same content.
func (s *Snapshot) Content(p string) ([]byte, bool) {
	b, ok := s.Files[p]
	if !ok {
		return nil, false
	}
	c, ok := s.content[b]
	if !ok {
		return nil, false
	}
	return c.b[:len(c.b):len(c.b)], true
}

// MaxFile bounds a file the walk reads; a larger one is skipped and counted.
const MaxFile = 16 << 20

// Stats counts work, for tests and diagnostics.
type Stats struct {
	Refreshes int
	Hashed    int // files read and hashed, over all refreshes
	Stats     int // entries stat'ed, over all refreshes
}

type statKey struct {
	size, mtime, ctime int64
	dev, ino           uint64
}

type entry struct {
	key  statKey
	blob Blob
	racy bool // modified too close to the read: re-read on the next refresh
}

// Workspace is one worktree. Its methods are safe for concurrent use;
// refreshes are serialised.
type Workspace struct {
	id      ID
	lim     Limits // a folder's caps; zero for a worktree (none)
	mu      sync.Mutex
	entries map[string]entry
	content map[Blob]*blob
	stats   Stats
	last    atomic.Pointer[Snapshot] // the newest snapshot a Refresh made
	col     collapse                 // a worktree's collapsed folders (collapse.go)
}

// Last returns the newest snapshot any Refresh made (nil: none yet),
// without walking or waiting for a refresh running now.
func (w *Workspace) Last() *Snapshot { return w.last.Load() }

// ErrNotWorktree is returned by Open when no directory at or above dir
// holds a .git.
var ErrNotWorktree = errors.New("not inside a git worktree")

// Open finds the worktree holding dir (the nearest directory at or above it
// with a .git entry) and returns it. Nothing is walked until Refresh.
func Open(ctx context.Context, dir string) (*Workspace, error) {
	abs, err := diskguard.Abs(dir)
	if err != nil {
		return nil, err
	}
	real, err := realpath(abs)
	if err != nil {
		return nil, err
	}
	for d := real; ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if fi, err := diskguard.Lstat(filepath.Join(d, ".git")); err == nil {
			id, err := identify(d, fi)
			if err != nil {
				return nil, err
			}
			w := &Workspace{id: id, entries: map[string]entry{}, content: map[Blob]*blob{}}
			if rel, err := filepath.Rel(d, real); err == nil && rel != "." {
				w.col.at = filepath.ToSlash(rel)
			}
			return w, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return nil, fmt.Errorf("%s: %w", dir, ErrNotWorktree)
		}
		d = parent
	}
}

// Limits caps a folder's walk (OpenFolder). A worktree's walk has none.
type Limits struct {
	Files int           // files listed; the walk stops at the next one
	Bytes int64         // their bytes, read into memory for search
	Time  time.Duration // one walk's time
	Depth int           // directory levels below the root entered
}

// FolderLimits are the caps of OpenFolder: a notes folder is far smaller.
// A walk cut by one lists what it reached, and Skipped.Cut says so; the
// next walk re-reads only what changed, so a cut by time goes further.
var FolderLimits = Limits{Files: 50_000, Bytes: 256 << 20, Time: 5 * time.Second, Depth: 64}

// OpenFolder opens the directory dir itself as a folder workspace: for a
// root outside any git worktree (Open's ErrNotWorktree). It is walked as a
// worktree is (never through a symlink, never into a directory holding a
// .git), with no ignore files and no registry; names starting with "."
// and directories named node_modules are skipped; lim caps the walk
// (zero fields: FolderLimits'). Nothing is walked until Refresh.
func OpenFolder(dir string, lim Limits) (*Workspace, error) {
	abs, err := diskguard.Abs(dir)
	if err != nil {
		return nil, err
	}
	real, err := realpath(abs)
	if err != nil {
		return nil, err
	}
	fi, err := diskguard.Stat(real)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s: not a directory", dir)
	}
	dev, ino, _ := changeset.SysStat(fi)
	if lim.Files <= 0 {
		lim.Files = FolderLimits.Files
	}
	if lim.Bytes <= 0 {
		lim.Bytes = FolderLimits.Bytes
	}
	if lim.Time <= 0 {
		lim.Time = FolderLimits.Time
	}
	if lim.Depth <= 0 {
		lim.Depth = FolderLimits.Depth
	}
	id := ID{Root: real, Dev: dev, Ino: ino, Folder: true}
	return &Workspace{id: id, lim: lim, entries: map[string]entry{}, content: map[Blob]*blob{}}, nil
}

// identify reads root/.git: a directory is the git directory; a file
// "gitdir: X" points at it. The common directory is named by the git
// directory's "commondir" file, if any.
func identify(root string, gitFi fs.FileInfo) (ID, error) {
	fi, err := diskguard.Stat(root)
	if err != nil {
		return ID{}, err
	}
	dev, ino, _ := changeset.SysStat(fi)
	id := ID{Root: root, Dev: dev, Ino: ino}
	dotgit := filepath.Join(root, ".git")
	switch {
	case gitFi.IsDir():
		id.GitDir = dotgit
	case gitFi.Mode().IsRegular():
		data, err := gitobj.ReadRegular(nil, dotgit, 64<<10, false)
		if err != nil {
			return ID{}, err
		}
		line, _, _ := strings.Cut(string(data), "\n")
		g, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
		if !ok {
			return ID{}, fmt.Errorf("%s: not a gitdir file", dotgit)
		}
		g = strings.TrimSpace(g)
		if !filepath.IsAbs(g) {
			g = filepath.Join(root, g)
		}
		id.GitDir = g
	default:
		return ID{}, fmt.Errorf("%s: neither a directory nor a gitdir file", dotgit)
	}
	if r, err := realpath(id.GitDir); err == nil {
		id.GitDir = r
	}
	id.Common = id.GitDir
	if data, err := gitobj.ReadRegular(nil, filepath.Join(id.GitDir, "commondir"), 64<<10, false); err == nil {
		c := strings.TrimSpace(string(data))
		if !filepath.IsAbs(c) {
			c = filepath.Join(id.GitDir, c)
		}
		if r, err := realpath(c); err == nil {
			id.Common = r
		} else {
			id.Common = filepath.Clean(c)
		}
	}
	return id, nil
}

// realpath resolves symlinks and then spells every element as its directory
// lists it, so two spellings of one directory on a case-insensitive file
// system give one string.
func realpath(p string) (string, error) {
	r, err := diskguard.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	r = filepath.Clean(r)
	vol := filepath.VolumeName(r)
	parts := strings.Split(strings.TrimPrefix(r[len(vol):], string(filepath.Separator)), string(filepath.Separator))
	cur := vol + string(filepath.Separator)
	for _, part := range parts {
		if part == "" {
			continue
		}
		name := part
		if ents, err := diskguard.ReadDir(cur); err == nil {
			found := false
			for _, e := range ents {
				if e.Name() == part {
					found = true
					break
				}
			}
			if !found {
				want, werr := diskguard.Stat(filepath.Join(cur, part))
				for _, e := range ents {
					if !strings.EqualFold(e.Name(), part) || werr != nil {
						continue
					}
					if got, err := diskguard.Stat(filepath.Join(cur, e.Name())); err == nil && os.SameFile(got, want) {
						name = e.Name()
						break
					}
				}
			}
		}
		cur = filepath.Join(cur, name)
	}
	return cur, nil
}

// ID returns the workspace's identity.
func (w *Workspace) ID() ID { return w.id }

// Stats returns the work counters.
func (w *Workspace) Stats() Stats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stats
}

// racyWindow: a file modified this close to (or after) the start of the
// sweep that read it may change again within its stat granularity without
// its key changing; it is re-read on the next refresh (git's "racy" rule).
const racyWindow = 2 * time.Second

// ErrWorkspaceChanged is returned when the root path no longer names the
// directory the workspace was opened on (moved, replaced by another
// worktree, or turned into a symlink), or the root no longer holds its
// .git (no longer a worktree root): nothing is read through it.
var ErrWorkspaceChanged = errors.New("workspace changed: the root is no longer the worktree that was opened")

// errFolderChanged is ErrWorkspaceChanged for a folder (OpenFolder).
type errFolderChanged struct{}

func (errFolderChanged) Error() string {
	return "the folder was moved, removed or replaced since it was opened"
}
func (errFolderChanged) Is(t error) bool { return t == ErrWorkspaceChanged }

// openRoot opens the root (openRootDir: same device and inode) and checks
// that it still holds a .git entry.
func openRoot(id ID) (*os.File, error) {
	root, err := openRootDir(id)
	if id.Folder {
		if errors.Is(err, ErrWorkspaceChanged) {
			err = errFolderChanged{}
		}
		return root, err // no .git to hold
	}
	if err != nil {
		return nil, err
	}
	if _, _, err := statAt(root, ".git"); err != nil {
		root.Close()
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w (its .git is gone)", ErrWorkspaceChanged)
		}
		return nil, err
	}
	return root, nil
}

type kind uint8

const (
	kindFile kind = iota
	kindDir
	kindSymlink
	kindSpecial
)

// Refresh brings the manifest up to date (stat as a hint) and returns an
// immutable view of it. The root's identity is checked first; a mismatch
// is ErrWorkspaceChanged.
func (w *Workspace) Refresh(ctx context.Context) (*Snapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.refresh(ctx)
}

// RefreshAfter is the newest snapshot of a walk begun at or after t: Last
// if it is one (a walk that finished while this one waited for the lock
// included), else a Refresh. Its wait for a running walk ends with ctx.
func (w *Workspace) RefreshAfter(ctx context.Context, t time.Time) (*Snapshot, error) {
	for !w.mu.TryLock() { // Lock cannot be cut: a walk stalled under it holds this one
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Millisecond):
		}
	}
	defer w.mu.Unlock()
	if s := w.last.Load(); s != nil && !s.Checked.Before(t) {
		return s, nil
	}
	return w.refresh(ctx)
}

func (w *Workspace) refresh(ctx context.Context) (*Snapshot, error) {
	w.stats.Refreshes++
	start := time.Now()
	b := gitobj.NewBudget(ctx, 0, 0)
	root, err := gitobj.GuardValue(b, func() (*os.File, error) { return openRoot(w.id) })
	if err != nil {
		if errors.Is(err, ErrWorkspaceChanged) {
			return nil, fmt.Errorf("%s: %w", w.id.Root, err)
		}
		return nil, err
	}
	defer root.Close()
	reg, err := readRegistry(w.id, nil)
	if err != nil {
		return nil, err
	}
	// git's ignore sources outside the tree are read once per refresh: a
	// changed core.excludesFile or info/exclude is seen by the next one.
	var repo changeset.IgnoreRepo
	if !w.id.Folder {
		repo = changeset.IgnoreRepo{Top: w.id.Root, GitDir: w.id.GitDir, CommonDir: w.id.Common}
	}
	wk := &walker{w: w, b: b, ctx: ctx, start: start, rules: changeset.NewIgnoreRules(b, repo), next: map[string]entry{},
		added: map[Blob]*blob{}, dirs: map[string]dirRec{}, registered: reg.under(), ignored: map[string]bool{}}
	walk := wk.worktree
	if w.id.Folder {
		walk = func(root *os.File) error {
			ents, err := wk.listing("", root)
			if err != nil || ents == nil {
				return err
			}
			return wk.dir("", root, ents)
		}
	}
	if err := walk(root); err != nil && !errors.Is(err, errCut) {
		return nil, err
	}
	wk.skipped.IgnoreNotes = wk.rules.Warnings()
	w.entries = wk.next
	// A new content map holding only what is still referenced. The previous
	// one (w.content) belongs to the previous snapshot as well and is only
	// read here, never written: the snapshot's readers race with nothing.
	live := make(map[Blob]*blob, len(w.entries))
	files := make(map[string]Blob, len(w.entries))
	for p, e := range w.entries {
		files[p] = e.blob
		if c, ok := wk.added[e.blob]; ok {
			live[e.blob] = c
		} else {
			live[e.blob] = w.content[e.blob]
		}
	}
	w.content = live
	sort.Strings(wk.skipped.NestedRoots)
	sort.Strings(wk.skipped.Symlinks)
	snap := &Snapshot{ID: w.id, Files: files, Checked: start, Skipped: wk.skipped, content: live, dirs: wk.dirs, reg: reg, ignored: wk.ignored}
	w.last.Store(snap)
	return snap, nil
}

type walker struct {
	w       *Workspace
	b       *gitobj.Budget
	ctx     context.Context
	start   time.Time
	rules   *changeset.IgnoreRules
	next    map[string]entry
	added   map[Blob]*blob // content read by this refresh; w.content is read only
	dirs    map[string]dirRec
	ignored map[string]bool
	skipped Skipped
	// registered: worktrees the registry names under the root; not entered
	// even without a .git (one being removed loses its .git first).
	registered map[string]bool
	bytes      int64 // a folder's: bytes of the files listed so far
	// tracked: the paths git tracks, when a folder over CollapseOver made
	// the walk ask; nil otherwise.
	tracked *trackedSet
	early   bool  // tracked unknown at the walk's start: every file is read in the first pass
	gitErr  error // why tracked could not be had
}

// errCut ends a folder's walk at a cap (Skipped.Cut says which).
var errCut = errors.New("folder walk cut")

// timeUp reports whether a folder's walk has run out of time before its
// next entry, and says so in Skipped.Cut.
func (wk *walker) timeUp() error {
	if !wk.w.id.Folder || time.Since(wk.start) < wk.w.lim.Time {
		return nil
	}
	wk.skipped.Cut = fmt.Sprintf("the walk stopped at the %s cap with %d files listed and searched; the next walk goes further", wk.w.lim.Time, len(wk.next))
	return errCut
}

// room reports whether a folder's walk may list one more file of size
// bytes: the file and byte caps are bounds, so a file that would pass one
// is left out, the walk stops, and Skipped.Cut says so. Only a file left
// out cuts.
func (wk *walker) room(size int64) error {
	lim := wk.w.lim
	switch {
	case !wk.w.id.Folder:
		return nil
	case len(wk.next) >= lim.Files:
		wk.skipped.Cut = fmt.Sprintf("only the first %d files are listed and searched (file cap)", len(wk.next))
	case wk.bytes+size > lim.Bytes:
		wk.skipped.Cut = fmt.Sprintf("only the first %d files are listed and searched (%d MiB cap)", len(wk.next), lim.Bytes>>20)
	default:
		return nil
	}
	return errCut
}

// hidden: a folder's walk skips names starting with "." and directories
// named node_modules.
func (wk *walker) hidden(name string, t fs.FileMode) bool {
	return wk.w.id.Folder && (strings.HasPrefix(name, ".") || name == "node_modules" && t.IsDir())
}

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// holdsGit reports whether a listing has an entry named .git in any case.
func holdsGit(ents []os.DirEntry) bool {
	for _, e := range ents {
		if strings.EqualFold(e.Name(), ".git") {
			return true
		}
	}
	return false
}

func budgetErr(err error) bool {
	return errors.Is(err, gitobj.ErrBudget) || errors.Is(err, gitobj.ErrTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// readAt reads the regular file name in dir (at p, for testHold; "" for
// none): at most max bytes (a longer file is an error), with its stat key
// on open and after the read.
func readAt(b *gitobj.Budget, dir *os.File, name, p string, max int64) (data []byte, open, after statKey, err error) {
	if err := b.Spend(1 + max/(64<<10)/16); err != nil {
		return nil, statKey{}, statKey{}, err
	}
	type res struct {
		data        []byte
		open, after statKey
	}
	hold := testHold
	r, err := gitobj.GuardValue(b, func() (res, error) {
		if hold != nil && p != "" {
			hold("read", p)
		}
		f, k, err := openFileAt(dir, name)
		if err != nil {
			return res{}, err
		}
		defer f.Close()
		if k.size > max {
			return res{}, fmt.Errorf("file larger than %d bytes", max)
		}
		got, err := io.ReadAll(io.LimitReader(f, max+1))
		if err != nil {
			return res{}, err
		}
		if int64(len(got)) > max {
			return res{}, fmt.Errorf("file larger than %d bytes", max)
		}
		k2, err := fileKey(f)
		if err != nil {
			return res{}, err
		}
		return res{got, k, k2}, nil
	})
	if err != nil {
		return nil, statKey{}, statKey{}, err
	}
	return r.data, r.open, r.after, nil
}

// dir is a folder's walk of the directory d, at rel (ents is its listing,
// from wk.listing or wk.openList). Every entry is reached through d's
// descriptor, so a component swapped for a symlink during the walk is
// refused, not followed. Its caps (time, files, bytes) are checked at each
// entry, so each file is stat'ed on its own, in walk order, never past a cap.
func (wk *walker) dir(rel string, d *os.File, ents []os.DirEntry) error {
	for _, e := range ents {
		name := e.Name()
		if strings.EqualFold(name, ".git") {
			continue // the root's own; a nested one stopped the walk above
		}
		if err := wk.timeUp(); err != nil {
			return err
		}
		p := join(rel, name)
		if wk.hidden(name, e.Type()) {
			wk.skipped.Hidden++
			continue
		}
		switch t := e.Type(); {
		case t&fs.ModeSymlink != 0:
			wk.skipped.Symlinks = append(wk.skipped.Symlinks, p)
		case t.IsDir():
			if wk.w.id.Folder && strings.Count(p, "/") >= wk.w.lim.Depth {
				wk.skipped.TooDeep++ // not opened: a deep chain holds no descriptors
				continue
			}
			if wk.rules.Dir(p) {
				wk.ignored[p] = true
				wk.skipped.Ignored++
				continue
			}
			sub, kents, err := wk.openList(d, p, name)
			if err != nil {
				return err
			}
			if sub == nil {
				continue
			}
			err = wk.dir(p, sub, kents)
			sub.Close()
			if err != nil {
				return err
			}
		case t.IsRegular():
			if wk.rules.File(p) {
				wk.ignored[p] = false
				wk.skipped.Ignored++
				continue
			}
			if err := wk.file(p, d, name, wk.statOne(p, d, name)); err != nil {
				return err
			}
		default:
			wk.skipped.Special++
		}
	}
	return nil
}

// statted is one file's lstat in d, taken in a directory's batch.
type statted struct {
	k   kind
	key statKey
	err error
	rd  *readRes // the parallel walk's read of the file, when its stat called for one (pwalk.go); nil: file reads it
}

// dirStats is one directory's file stats, taken in one guarded batch
// before its entries are walked, and handed out in the same order.
type dirStats struct {
	names []string
	got   []statted
	err   error // the batch's: every file past got
	next  int
}

// take is the stat of name, the next file of the batch.
func (s *dirStats) take(name string) statted {
	i := s.next
	if i >= len(s.names) || s.names[i] != name { // never: the walk takes them in the batch's order
		return statted{err: fmt.Errorf("%s: stat taken out of order", name)}
	}
	s.next++
	if i < len(s.got) {
		return s.got[i]
	}
	return statted{err: s.err}
}

// statOne lstats the file name of d (at p) in a guarded call of its own.
func (wk *walker) statOne(p string, d *os.File, name string) statted {
	touch("stat", p)
	hold := testHold
	st, err := gitobj.GuardValue(wk.b, func() (statted, error) {
		if hold != nil {
			hold("stat", p)
		}
		k, key, err := statAt(d, name)
		return statted{k: k, key: key, err: err}, nil
	})
	if err != nil {
		return statted{err: err}
	}
	return st
}

// statAll lstats the files names of d (at rel) in one guarded run
// (gitobj.GuardEach), for a worktree's walk, which has no caps: each stat
// keeps the time limit it would have alone, for one hand-off per directory
// instead of one per file. A give-up (the budget's, a time-out, the
// context's) is returned at once: the walk ends with it, as at a file's own
// stat. Any other error stopping the run (git object reads dead) is each
// remaining file's, as it would be at each one's own stat.
func (wk *walker) statAll(rel string, d *os.File, names []string, skip func() bool) (*dirStats, error) {
	for _, name := range names {
		touch("stat", join(rel, name))
	}
	hold := testHold
	got, err := gitobj.GuardEach(wk.b, len(names), func(i int) statted {
		if skip != nil && skip() { // the parallel walk gave up before this directory: no new step
			return statted{err: errNotWalked}
		}
		if hold != nil {
			hold("stat", join(rel, names[i]))
		}
		k, key, err := statAt(d, names[i])
		return statted{k: k, key: key, err: err}
	})
	if err != nil && budgetErr(err) {
		return nil, err
	}
	return &dirStats{names: names, got: got, err: err}, nil
}

// file is the file p (name in d) by its stat st: unchanged since the last
// walk, or read and hashed.
func (wk *walker) file(p string, d *os.File, name string, st statted) error {
	k, key, err := st.k, st.key, st.err
	wk.w.stats.Stats++
	if err != nil {
		if budgetErr(err) {
			return err
		}
		wk.skipped.Unreadable++
		return nil
	}
	if k != kindFile {
		wk.skipped.Special++
		return nil
	}
	if key.size > MaxFile {
		wk.skipped.TooLarge = append(wk.skipped.TooLarge, p)
		return nil
	}
	if err := wk.room(key.size); err != nil {
		return err
	}
	if old, ok := wk.w.entries[p]; ok && old.key == key && !old.racy {
		wk.next[p] = old
		wk.bytes += key.size
		return nil
	}
	var data []byte
	var open, after statKey
	var blob Blob
	if r := st.rd; r != nil { // read and hashed by the parallel walk, under the same guard
		data, open, after, blob, err = r.data, r.open, r.after, r.sum, r.err
	} else if d == nil { // the parallel walk's commit: never, its stat job read every file this reaches
		return fmt.Errorf("%s: %w", p, errNotWalked)
	} else {
		data, open, after, err = readAt(wk.b, d, name, p, MaxFile)
		if err == nil {
			blob = Blob(sha256.Sum256(data))
		}
	}
	if err != nil {
		if budgetErr(err) {
			return err
		}
		wk.skipped.Unreadable++
		return nil
	}
	if err := wk.room(int64(len(data))); err != nil { // it grew since its stat
		return err
	}
	wk.w.stats.Hashed++
	// The key is taken on the open descriptor and again after the read: a
	// swap or a write in between shows as a changed key and the file is
	// read again next time.
	if open != key || after != key {
		key = statKey{size: -1}
	}
	c, ok := wk.w.content[blob]
	if !ok || !bytes.Equal(c.b, data) {
		c, ok = wk.added[blob]
	}
	if !ok || !bytes.Equal(c.b, data) {
		c = intern(blob, data)
	}
	wk.added[blob] = c
	wk.next[p] = entry{key: key, blob: blob, racy: wk.racy(key)}
	wk.bytes += int64(len(data))
	return nil
}

// racy: a key that moved during a read, or a modification too close to
// (or after) the sweep's start to trust the key's granularity.
func (wk *walker) racy(key statKey) bool {
	return key.size < 0 || !time.Unix(0, key.mtime).Before(wk.start.Add(-racyWindow))
}

// Check is the state of a shown hit against the file's current bytes.
type Check string

const (
	CheckSame  Check = "same"  // the line still reads as shown
	CheckMoved Check = "moved" // the text is in the file, on another line
	CheckGone  Check = "gone"  // the file or the text is gone, or the workspace changed
)

// Verify checks that the root still names the worktree the snapshot was
// taken from; otherwise ErrWorkspaceChanged.
func (s *Snapshot) Verify() error {
	root, err := gitobj.GuardValue(nil, func() (*os.File, error) { return openRoot(s.ID) })
	if err != nil {
		return err
	}
	return root.Close()
}

// readNow reads the file at rel now, from inside the root: the root's
// identity is checked, each directory is opened through its parent without
// following a symlink, and a directory holding a .git (another worktree)
// is not entered.
func (s *Snapshot) readNow(rel string) ([]byte, error) {
	if !fs.ValidPath(rel) || rel == "." {
		return nil, fs.ErrInvalid
	}
	parts := strings.Split(rel, "/")
	return gitobj.GuardValue(nil, func() ([]byte, error) {
		d, err := openRoot(s.ID)
		if err != nil {
			return nil, err
		}
		defer func() { d.Close() }()
		for i, name := range parts[:len(parts)-1] {
			if strings.EqualFold(name, ".git") {
				return nil, fs.ErrNotExist
			}
			sub, err := openDirAt(d, name)
			if err != nil {
				return nil, err
			}
			d.Close()
			d = sub
			if _, _, err := statAt(d, ".git"); err == nil {
				return nil, fmt.Errorf("%s: %w", strings.Join(parts[:i+1], "/"), errNestedRoot)
			}
		}
		got, _, _, err := readAt(nil, d, parts[len(parts)-1], "", MaxFile)
		return got, err
	})
}

var errNestedRoot = errors.New("directory holds a .git: another worktree")

// Unchanged reports whether rel's bytes on disk now are the snapshot's
// (read as readNow reads: inside the root, no symlink, at most MaxFile).
func (s *Snapshot) Unchanged(rel string) bool {
	want, ok := s.Files[rel]
	b, err := s.readNow(rel)
	return ok && err == nil && Blob(sha256.Sum256(b)) == want
}

// Recheck reads the file at rel (relative to the snapshot's root) now and
// says whether line (1-based) still holds text, and if not, where it went
// (newLine 0 when gone).
func (s *Snapshot) Recheck(rel string, line int, text string) (Check, int) {
	return s.RecheckFunc(rel, line, func(l []byte) bool { return string(l) == text })
}

// RecheckFunc is Recheck with the comparison given: same reports whether a
// line (without its line ending) is the shown one. The bytes are read from
// inside the root only (see readNow); a changed root, a symlinked
// component or a nested worktree on the path is "gone".
func (s *Snapshot) RecheckFunc(rel string, line int, same func(l []byte) bool) (Check, int) {
	data, err := s.readNow(rel)
	if err != nil {
		return CheckGone, 0
	}
	n := 0
	found := 0
	for len(data) > 0 || n == 0 {
		n++
		l := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			l, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		l = bytes.TrimSuffix(l, []byte("\r"))
		if same(l) {
			if n == line {
				return CheckSame, n
			}
			if found == 0 {
				found = n
			}
		}
		if data == nil {
			break
		}
	}
	if found > 0 {
		return CheckMoved, found
	}
	return CheckGone, 0
}
