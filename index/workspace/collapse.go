package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// CollapseOver: a worktree's folder (not the root, nor the folder the
// workspace was opened on or one above it) holding more untracked
// files than this, and more untracked files than tracked ones, is one
// entry (Skipped.Collapsed): its untracked files are not listed, read or
// searched until it is opened (OpenCollapsed). Its tracked files are
// listed as anywhere else. The decision is bottom-up: the deepest folders
// over it are collapsed, and their files no longer count for the folders
// above. A folder's walk (OpenFolder) collapses nothing.
const CollapseOver = 2000

// Folder is a collapsed folder.
type Folder struct {
	Dir     string // slash, relative to Root
	Files   int    // untracked files in it (outside folders collapsed or opened below it): not listed
	Tracked int    // tracked files in it: listed and searched
}

// gitTimeout bounds the one git call a refresh may make (a var: tests
// shorten it).
var gitTimeout = 10 * time.Second

// gitFloor: git stopped by the caller's deadline after running at least
// this long was slow and is backed off from; given less (the walk ate the
// deadline) it was starved, which is not git's failure (starvedErr).
const gitFloor = time.Second

// starvedErr is git's error when the caller cut it short: its context
// cancelled (Close, a newer click), or its deadline reached before git
// had gitFloor. No backoff is kept and no note blames git.
type starvedErr struct{ err error }

func (e starvedErr) Error() string { return e.err.Error() }
func (e starvedErr) Unwrap() error { return e.err }

// gitRetry: after git failed, it is not asked again for this long.
const gitRetry = time.Minute

// collapse is a worktree's state about collapsed folders: the folders the
// person opened, and the tracked paths as git last listed them, keyed by
// the stat of git's index file (git ls-files reads only that file).
type collapse struct {
	mu     sync.Mutex
	opened map[string]bool // folders opened (OpenCollapsed); dropped when a refresh finds one no longer over CollapseOver

	git     *gitlist.Lister
	gitErr  error     // the last failure to get the tracked set (New, Tracked or NameKey)
	gitAt   time.Time // when gitErr was had: git is not asked again for gitRetry
	key     statKey   // of the index file when tracked was listed
	keyRacy bool      // the index changed too close to the listing: list again next time
	tracked *trackedSet
	// at: the folder Open was given, below the root ("" the root): an
	// editor opened there. It and every folder above it are never
	// collapsed: the editor lists only what is below it, so a collapsed
	// folder holding it would have no row to open it from.
	at  string
	big bool // the last walk found a folder over CollapseOver: the next asks git first
}

// OpenCollapsed opens the collapsed folder dir (slash, relative to the
// root): the next refresh lists, reads and searches its files like any
// folder's. The choice lasts until a refresh finds dir gone or no longer
// over CollapseOver; if it grows past it again it is collapsed again.
// It returns false if the last snapshot did not collapse dir.
func (w *Workspace) OpenCollapsed(dir string) bool {
	s := w.Last()
	if s == nil || !slices.ContainsFunc(s.Skipped.Collapsed, func(f Folder) bool { return f.Dir == dir }) {
		return false
	}
	w.col.mu.Lock()
	defer w.col.mu.Unlock()
	if w.col.opened == nil {
		w.col.opened = map[string]bool{}
	}
	w.col.opened[dir] = true
	return true
}

// testTouch, when set (tests), is told every file system call a refresh's
// walk makes: op ("readdir", "open", "stat", "read") and the path.
// testHold, when set (tests), runs inside the guarded call before the
// syscall: "readdir" (after a subdirectory's open), each "stat" and each
// "read" (a file's or an ignore file's open and read).
var (
	testTouch func(op, rel string)
	testHold  func(op, rel string)
)

func touch(op, rel string) {
	if testTouch != nil {
		testTouch(op, rel)
	}
}

// node is a directory as the walk listed it.
type node struct {
	rel, name string
	kids      []*node
	files     []string // regular files the ignore rules keep, by name
	later     int      // of them, untracked ones not yet stat'ed or read (wk.early false)
	cand      int      // files in the subtree
	tracked   int      // tracked files in the subtree
	untracked int      // untracked files in the subtree, outside folders collapsed or opened below
	collapsed bool     // collapsed, or inside a collapsed folder and not opened: tracked files only
	opened    bool
	hasOpened bool // an opened folder below
	work      bool // files to stat and read in the second pass, here or below
}

// list is a worktree walk's first pass: it lists d (at rel; ents is its
// listing, from wk.listing or wk.openList) and every directory below it
// the boundary and the ignore rules let it enter, reads the ignore files,
// and stats and reads the files it may: every file when wk.early (which
// files git tracks is not known yet), else the tracked ones (never
// hidden); the untracked ones wait for the second pass, which knows which
// folders are collapsed.
func (wk *walker) list(rel string, d *os.File, ents []os.DirEntry) (*node, error) {
	n := &node{rel: rel, name: rel[strings.LastIndexByte(rel, '/')+1:]}
	// The files' fates first: the ones to stat are stat'ed in one batch.
	fate := make([]fileFate, len(ents))
	var names []string
	for i, e := range ents {
		name := e.Name()
		if strings.EqualFold(name, ".git") || !e.Type().IsRegular() {
			continue
		}
		p := join(rel, name)
		switch {
		case wk.rules.File(p):
			fate[i] = fateIgnored
		case !wk.early && !wk.isTracked(p):
			fate[i] = fateLater
		default:
			fate[i] = fateStat
			names = append(names, name)
		}
	}
	st, err := wk.statAll(rel, d, names, nil)
	if err != nil {
		return nil, err
	}
	for i, e := range ents {
		name := e.Name()
		if strings.EqualFold(name, ".git") {
			continue
		}
		p := join(rel, name)
		switch t := e.Type(); {
		case t&fs.ModeSymlink != 0:
			wk.skipped.Symlinks = append(wk.skipped.Symlinks, p)
		case t.IsDir():
			if wk.rules.Dir(p) {
				wk.ignored[p] = true
				wk.skipped.Ignored++
				continue
			}
			sub, kents, err := wk.openList(d, p, name)
			if err != nil {
				return nil, err
			}
			if sub == nil {
				continue
			}
			k, err := wk.list(p, sub, kents)
			sub.Close()
			if err != nil {
				return nil, err
			}
			n.kids = append(n.kids, k)
			n.cand += k.cand
		case t.IsRegular():
			if fate[i] == fateIgnored {
				wk.ignored[p] = false
				wk.skipped.Ignored++
				continue
			}
			n.files = append(n.files, name)
			if fate[i] == fateLater {
				n.later++
				continue
			}
			if err := wk.file(p, d, name, st.take(name)); err != nil {
				return nil, err
			}
		default:
			wk.skipped.Special++
		}
	}
	n.cand += len(n.files)
	return n, nil
}

// fileFate is what a directory's walk does with one of its regular files.
type fileFate uint8

const (
	fateNone    fileFate = iota // not a regular file the walk looks at
	fateStat                    // stat'ed (and read if changed)
	fateIgnored                 // the ignore rules leave it out
	fateLater                   // untracked: the second pass decides
)

// listing lists the root d in one guarded call and hands the listing to
// listed. A directory below it is opened and listed in one (openList).
func (wk *walker) listing(rel string, d *os.File) ([]os.DirEntry, error) {
	if err := wk.b.Err(); err != nil {
		return nil, err
	}
	touch("readdir", rel)
	hold := testHold
	l, err := gitobj.GuardValue(wk.b, func() (dirListing, error) {
		if hold != nil {
			hold("readdir", rel)
		}
		return listDir(d)
	})
	if err != nil {
		if budgetErr(err) {
			return nil, err
		}
		wk.skipped.Unreadable++
		return nil, nil
	}
	return wk.listed(rel, d, l)
}

// dirListing is a directory's listing, with the directory's key taken
// before it: a .git that lands after it changes the key, so a query
// re-lists (Fence).
type dirListing struct {
	key  statKey
	ents []os.DirEntry
}

// listDir lists d through a descriptor of its own (closed before it
// returns), so a call abandoned in GuardValue never shares d's state.
func listDir(d *os.File) (dirListing, error) {
	ld, err := dupDir(d)
	if err != nil {
		return dirListing{}, err
	}
	defer ld.Close()
	k, err := fileKey(ld)
	if err != nil {
		return dirListing{}, err
	}
	got, err := ld.ReadDir(-1)
	return dirListing{k, got}, err
}

// listed records d's listing (at rel) and reads its own ignore file: the
// part of a directory's walk both walks share. nil entries and no error:
// d is a nested root.
func (wk *walker) listed(rel string, d *os.File, l dirListing) ([]os.DirEntry, error) {
	return wk.listedBy(rel, l, func(name string) ([]byte, error) {
		touch("read", join(rel, name))
		data, _, _, err := readAt(wk.b, d, name, join(rel, name), 4<<20)
		return data, err
	})
}

// listedBy is listed with the directory's ignore files read by read, which
// is called for each in name order until one gives up (the parallel walk
// hands over the reads its listing job made).
func (wk *walker) listedBy(rel string, l dirListing, read func(name string) ([]byte, error)) ([]os.DirEntry, error) {
	key, ents := l.key, l.ents
	if rel != "" {
		rec := dirRec{key: key, racy: wk.racy(key), nested: holdsGit(ents)}
		wk.dirs[rel] = rec
		if rec.nested || wk.registered[rel] {
			wk.skipped.NestedRoots = append(wk.skipped.NestedRoots, rel)
			return nil, nil
		}
	}
	if err := wk.b.Spend(int64(len(ents))); err != nil {
		return nil, err
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	// The directory's own ignore file first: it governs its entries.
	for _, e := range ents {
		if !wk.w.id.Folder && wk.rules.IsIgnoreFile(e.Name()) && e.Type().IsRegular() {
			if data, err := read(e.Name()); err == nil {
				wk.rules.Add(rel, data)
			} else if budgetErr(err) {
				return nil, err
			}
		}
	}
	if ents == nil {
		ents = []os.DirEntry{}
	}
	return ents, nil
}

// openList opens the directory name in d (at p) and lists it, in one
// guarded call, and hands the listing to listed. A nil directory and no
// error: it is a nested root, or could not be opened or listed (counted
// unreadable); the caller goes on to the next entry. The directory
// returned is the caller's to close.
func (wk *walker) openList(d *os.File, p, name string) (*os.File, []os.DirEntry, error) {
	if err := wk.b.Err(); err != nil {
		return nil, nil, err
	}
	touch("open", p)
	touch("readdir", p)
	o, err := guardedOpenList(wk.b, d, p, name)
	if err != nil {
		if budgetErr(err) {
			return nil, nil, err
		}
		wk.skipped.Unreadable++
		return nil, nil, nil
	}
	ents, err := wk.listed(p, o.f, o.l)
	if err != nil || ents == nil {
		o.f.Close()
		return nil, nil, err
	}
	return o.f, ents, nil
}

// openDir is a directory openList's guarded call opened and listed: an
// io.Closer, so a result dropped by an abandoned call is closed.
type openDir struct {
	f *os.File
	l dirListing
}

func (o *openDir) Close() error { return o.f.Close() }

// openDir opens the directory name in d (at p) for the second pass, which
// does not list it; an error other than the budget's is counted unreadable.
func (wk *walker) openDir(d *os.File, p, name string) (*os.File, error) {
	touch("open", p)
	sub, err := gitobj.GuardValue(wk.b, func() (*os.File, error) { return openDirAt(d, name) })
	if err != nil && !budgetErr(err) {
		wk.skipped.Unreadable++
	}
	return sub, err
}

// worktree is a worktree's walk: list the tree (reading what may be read
// at once), decide which folders are collapsed, then read the untracked
// files of the rest. Which files git tracks is asked only once a refresh
// has found a folder over CollapseOver (and again only when git's index
// changes): until then the walk is the one-pass walk it always was.
func (wk *walker) worktree(root *os.File) error {
	c := &wk.w.col
	wk.early = true
	if c.big {
		if t, err := wk.w.trackedPaths(wk.ctx); err == nil {
			wk.tracked, wk.early = t, false
		} else {
			wk.gitErr = err
		}
	}
	ents, err := wk.listing("", root)
	if err != nil || ents == nil {
		return err
	}
	top, err := wk.listAll(root, ents)
	if err != nil {
		return err
	}
	c.big = slices.ContainsFunc(top.kids, func(k *node) bool { return k.cand > CollapseOver })
	if !c.big {
		c.mu.Lock()
		c.opened = nil // nothing is over: every choice is spent
		c.mu.Unlock()
		if wk.early {
			return nil
		}
		markAll(top) // read what waits: nothing is collapsed
		return wk.read(top, root)
	}
	if wk.tracked == nil && wk.gitErr == nil {
		// The first refresh to find one: every file was read already; the
		// untracked ones of collapsed folders are dropped below.
		wk.tracked, wk.gitErr = wk.w.trackedPaths(wk.ctx)
	}
	if wk.gitErr != nil { // only with wk.early: every file was read, nothing is collapsed
		if !errors.As(wk.gitErr, new(starvedErr)) { // starved: not git's failure, no note
			wk.skipped.CollapseNote = "untracked folders are listed in full: which files git tracks is not known: " + display.SafeLine(wk.gitErr.Error())
		}
		return nil
	}
	wk.decide(top)
	if wk.early {
		wk.drop(top)
		return nil
	}
	return wk.read(top, root)
}

// markAll marks every node with files waiting as work.
func markAll(n *node) bool {
	for _, k := range n.kids {
		if markAll(k) {
			n.work = true
		}
	}
	n.work = n.work || n.later > 0
	return n.work
}

// decide marks the collapsed and opened folders below top, bottom-up,
// and which nodes have untracked files left to read (work).
func (wk *walker) decide(top *node) {
	keep := map[string]bool{}
	c := &wk.w.col
	c.mu.Lock()
	opened := c.opened
	c.mu.Unlock()
	var walk func(n *node, isRoot bool)
	walk = func(n *node, isRoot bool) {
		for _, f := range n.files {
			if wk.isTracked(join(n.rel, f)) {
				n.tracked++
			} else {
				n.untracked++
			}
		}
		for _, k := range n.kids {
			walk(k, false)
			n.tracked += k.tracked
			n.untracked += k.untracked
			n.hasOpened = n.hasOpened || k.opened || k.hasOpened
		}
		if isRoot || n.untracked <= CollapseOver || n.untracked <= n.tracked || holds(n.rel, c.at) {
			return
		}
		if opened[n.rel] {
			n.opened = true
			keep[n.rel] = true
		} else {
			n.collapsed = true
			wk.skipped.Collapsed = append(wk.skipped.Collapsed, Folder{Dir: n.rel, Files: n.untracked, Tracked: n.tracked})
		}
		n.untracked = 0 // handled here: not counted again above
	}
	walk(top, true)
	// Collapsed is inherited down to the next opened folder; work is what
	// is left to read outside collapsed folders.
	var mark func(n *node, in bool) bool
	mark = func(n *node, in bool) bool {
		n.collapsed = n.collapsed || in && !n.opened
		for _, k := range n.kids {
			if mark(k, n.collapsed) {
				n.work = true
			}
		}
		n.work = n.work || !n.collapsed && n.later > 0
		return n.work
	}
	mark(top, false)
	sort.Slice(wk.skipped.Collapsed, func(i, j int) bool { return wk.skipped.Collapsed[i].Dir < wk.skipped.Collapsed[j].Dir })
	c.mu.Lock()
	for d := range c.opened {
		if !opened[d] { // opened while this refresh ran: the next one decides
			keep[d] = true
		}
	}
	c.opened = keep
	c.mu.Unlock()
}

func (wk *walker) isTracked(p string) bool { return wk.tracked.has(p) }

// holds reports whether the folder dir is at or above the folder at.
func holds(dir, at string) bool {
	return at == dir || strings.HasPrefix(at, dir+"/")
}

// trackedSet is the paths git's index holds: by their bytes, and by
// gitlist's name key (case folding where the disk folds case, NFC where it
// ignores normalization), so a name the disk spells otherwise than the
// index (NFD on disk, NFC in the index under core.precomposeunicode; a
// case-only difference on a case-insensitive disk) is still tracked.
type trackedSet struct {
	exact map[string]bool
	keyed map[string]bool     // key(p); nil when key is nil
	key   func(string) string // gitlist.Lister.NameKey; nil: bytes only
}

func (t *trackedSet) has(p string) bool {
	if t == nil {
		return false
	}
	if t.exact[p] {
		return true
	}
	return t.key != nil && t.keyed[t.key(p)]
}

// drop takes the untracked files of collapsed folders out of what the
// walk read (wk.early: everything was read).
func (wk *walker) drop(n *node) {
	if n.collapsed {
		for _, f := range n.files {
			if p := join(n.rel, f); !wk.isTracked(p) {
				delete(wk.next, p)
			}
		}
	}
	for _, k := range n.kids {
		wk.drop(k)
	}
}

// read is a worktree walk's second pass over n (open as d): stat and read
// the untracked files waiting outside collapsed folders, opening only
// the directories that hold some.
func (wk *walker) read(n *node, d *os.File) error {
	if !n.collapsed && n.later > 0 {
		var names []string
		for _, name := range n.files {
			if !wk.isTracked(join(n.rel, name)) { // a tracked one was read by the first pass
				names = append(names, name)
			}
		}
		st, err := wk.statAll(n.rel, d, names, nil)
		if err != nil {
			return err
		}
		for _, name := range names {
			if err := wk.file(join(n.rel, name), d, name, st.take(name)); err != nil {
				return err
			}
		}
	}
	for _, k := range n.kids {
		if !k.work {
			continue
		}
		sub, err := wk.openDir(d, k.rel, k.name)
		if err != nil {
			if budgetErr(err) {
				return err
			}
			continue
		}
		err = wk.read(k, sub)
		sub.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// trackedPaths is the set of paths git's index holds, listed again only
// when the index file's stat changed. A failure (gitlist.New, Tracked,
// NameKey; a timeout too) is kept for gitRetry: until then git is not
// asked again and the walk collapses nothing, so a slow git costs one
// refresh its timeout, not every query's. A starved git (starvedErr) is
// not kept: the next refresh asks again. Called with w.mu held (Refresh).
func (w *Workspace) trackedPaths(ctx context.Context) (*trackedSet, error) {
	c := &w.col
	fi, err := diskguard.Stat(filepath.Join(w.id.GitDir, "index"))
	var key statKey
	switch {
	case err == nil:
		dev, ino, ctime := changeset.SysStat(fi)
		key = statKey{size: fi.Size(), mtime: fi.ModTime().UnixNano(), ctime: ctime, dev: dev, ino: ino}
	case errors.Is(err, fs.ErrNotExist):
		key = statKey{size: -2} // no index yet: nothing is tracked
	default:
		return nil, err
	}
	if c.tracked != nil && c.key == key && !c.keyRacy {
		return c.tracked, nil
	}
	if c.gitErr != nil && time.Since(c.gitAt) < gitRetry {
		return nil, c.gitErr
	}
	start := time.Now()
	t, err := w.listTracked(ctx)
	if err != nil {
		if e := ctx.Err(); gitlist.KindOf(err) == gitlist.Timeout && (errors.Is(e, context.Canceled) || (e != nil && time.Since(start) < gitFloor)) {
			return nil, starvedErr{err}
		}
		c.gitErr, c.gitAt = err, time.Now()
		return nil, err
	}
	c.gitErr = nil
	c.tracked, c.key = t.set, key
	c.keyRacy = key.size >= 0 && !time.Unix(0, key.mtime).Before(t.at.Add(-racyWindow))
	return t.set, nil
}

type listed struct {
	set *trackedSet
	at  time.Time
}

// listTracked asks git for the tracked paths and the disk's name key.
func (w *Workspace) listTracked(ctx context.Context) (listed, error) {
	c := &w.col
	if c.git == nil {
		ctx, cancel := context.WithTimeout(ctx, gitTimeout)
		l, err := gitlist.New(ctx, w.id.Root, gitlist.Options{Timeout: gitTimeout})
		cancel()
		if err != nil {
			return listed{}, err
		}
		c.git = l
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	paths, err := c.git.Tracked(ctx)
	if err != nil {
		return listed{}, err
	}
	key, err := c.git.NameKey(ctx)
	if err != nil {
		return listed{}, err
	}
	pre := c.git.Prefix() // "" for a worktree's root; kept general
	t := &trackedSet{exact: make(map[string]bool, len(paths)), key: key}
	if key != nil {
		t.keyed = make(map[string]bool, len(paths))
	}
	for _, p := range paths {
		if q, ok := strings.CutPrefix(p, pre); ok {
			t.exact[q] = true
			if key != nil {
				t.keyed[key(q)] = true
			}
		}
	}
	return listed{t, start}, nil
}

// collapsedLine is Skipped.Short's line for collapsed folders: each
// folder and its untracked files (the first three, then how many more).
func collapsedLine(fs []Folder) string {
	if len(fs) == 0 {
		return ""
	}
	var names []string
	for i, f := range fs {
		if i == 3 {
			names = append(names, fmt.Sprintf("%d more", len(fs)-3))
			break
		}
		names = append(names, fmt.Sprintf("%s/ (%d files)", display.SafeLine(f.Dir), f.Files))
	}
	return fmt.Sprintf("untracked %s not listed or searched until opened (over %d files each)", strings.Join(names, ", "), CollapseOver)
}
