// Package fileid decides once, at the boundary, which file a path names in
// a workspace: the file system's own answer, not the path's text. On a
// case-insensitive volume (the default on macOS) "C.go" and "c.go" are one
// file; on APFS a name in NFD and the same name in NFC are one file; a
// symlink and its target are one file. Every caller that keys anything by
// file (tabs, multibuffer documents, comments, the control channel) asks
// Names.Name and keys by what it returns, so one file is one key.
//
// The name is the spelling the directory itself holds, found by identity
// (os.SameFile: device and inode), with symlinks resolved while the target
// stays inside the workspace. Nothing here depends on knowing a volume's
// folding rule: the directory listing and the inode say it. A path whose
// file does not exist yet keeps its own spelling past the last directory
// that exists. When the file system cannot be asked (an error, a store that
// is not the local disk), the name is the path's text, as before.
//
// Asking costs file system calls (a look at the file, a listing of every
// directory above it), so it is never done on the host's UI thread (R102):
// Name and Batch run where the path comes in (a review's load, an Open's
// goroutine); the UI goroutine asks Lookup, which only remembers.
package fileid

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"golang.org/x/text/unicode/norm"
)

// The file system calls, variables so that a test can count or stall them.
var (
	lstat        = diskguard.Lstat
	stat         = diskguard.Stat
	readDir      = diskguard.ReadDir
	evalSymlinks = diskguard.EvalSymlinks
)

// Names maps paths to workspace names. Safe for concurrent use.
type Names struct {
	root string // as configured, absolute and clean
	real string // root as the file system spells it ("" when unknown)

	mu sync.Mutex
	// memo: lexical name -> the name Name gave it last, for existing files
	// only. It decides nothing (R102 follow-up, front): Name resolves every
	// path anew; Lookup and Known answer from it unchecked, a suggestion
	// of a spelling for painting and for what is open. A name is its own
	// lexical name too.
	memo map[string]string
	// fold: on a volume that folds case (folds, probed at New), each
	// remembered name by its folded form (foldKey: lower case, Unicode NFC):
	// Known's answer for another case, or another normal form
	fold  map[string]string
	folds bool
	// learnt: the directories LearnLinks listed, with their modification
	// time then: listed again only when an entry came or went since
	learnt map[string]time.Time
}

// New returns the names of the workspace at root (absolute). It asks the
// file system (the root's own spelling, which lists every directory above
// it): not on the UI goroutine.
func New(root string) *Names { return newNames(root, false) }

// NewCanonical is New for a root the caller has already spelled as the
// file system does (symlinks resolved, every component as its directory
// lists it: comments.Canonical's answer, or a Names' own): the root's
// ancestors are not listed again. Names inside the workspace are resolved
// at each Name as with New; only the root's spelling is taken on trust.
//
// A root that is not canonical is the caller's bug, not checked: names
// keep the root's text as their base; a link (or a file) whose resolved
// path lies under the root's real spelling but not under its text is then
// named by its own name, not its target's (two documents for one file,
// as for a link that leaves the workspace). Case or normal form of the
// root alone changes no name (names are relative to it).
func NewCanonical(root string) *Names { return newNames(root, true) }

func newNames(root string, canonical bool) *Names {
	n := &Names{root: filepath.Clean(root), memo: map[string]string{}, fold: map[string]string{}}
	if _, err := stat(n.root); err != nil {
		return n // no root on this disk (another store's): names are the paths' text
	}
	if canonical {
		n.real = n.root
	} else if r, err := newWalker().canon(n.root, true); err == nil {
		n.real = r
	}
	// does the volume fold case? the nearest of the root and its ancestors
	// with a cased name, under another case of that name
	for d := n.root; filepath.Dir(d) != d; d = filepath.Dir(d) {
		base := filepath.Base(d)
		if strings.ToUpper(base) == strings.ToLower(base) {
			continue
		}
		other := strings.ToUpper(base)
		if other == base {
			other = strings.ToLower(base)
		}
		di, err := stat(d)
		gi, gerr := stat(filepath.Join(filepath.Dir(d), other))
		n.folds = err == nil && gerr == nil && os.SameFile(di, gi)
		break
	}
	return n
}

// ErrOutside: the path is not inside the workspace.
var ErrOutside = errors.New("not inside the workspace")

// Name returns the workspace name of p (absolute, or relative to the root):
// slash-separated, relative to the root, the same for every spelling of
// one file. A path that is lexically outside the root is refused. It asks
// the file system: never on the UI goroutine (Lookup is for that).
func (n *Names) Name(p string) (string, error) { return n.name(p, n.walker()) }

// walker is a walker that knows the root's spelling (decided at New): a
// path under it is spelled from there, its ancestors not listed again for
// every name (they were listed once, at New).
func (n *Names) walker() *walker {
	w := newWalker()
	if n.real != "" {
		w.dirs[n.real] = spelledDir{s: n.real, exists: true}
	}
	return w
}

// lexical is p's name by its text alone, and p absolute and clean.
func (n *Names) lexical(p string) (lex, abs string, err error) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(n.root, filepath.FromSlash(p))
	}
	p = filepath.Clean(p)
	r, err := filepath.Rel(n.root, p)
	if err != nil || r == "." || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", "", ErrOutside
	}
	return filepath.ToSlash(r), p, nil
}

func (n *Names) name(p string, w *walker) (string, error) {
	lex, p, err := n.lexical(p)
	if err != nil {
		return "", err
	}
	if n.real == "" {
		return lex, nil
	}
	// resolved now, every time: a remembered name is an answer about the
	// past (a link retargeted, a folder swapped for a link, a case-only
	// rename), so it is never the answer
	name := n.decide(p, lex, w)
	_, serr := stat(p)
	n.mu.Lock()
	if serr == nil {
		// Only an existing file is remembered: a name for a file not there
		// yet is decided again when it is.
		n.memo[lex] = name
		n.memo[name] = name
		if n.folds {
			n.fold[foldKey(lex)] = name
			n.fold[foldKey(name)] = name
		}
	} else {
		// gone: no case of it is there either (a volume that folds case
		// spells one entry by every case), so Known forgets it too
		delete(n.memo, lex)
		delete(n.fold, foldKey(lex))
	}
	n.mu.Unlock()
	return name, nil
}

// Lookup is the name Name gave p last (or gave a spelling of it that is
// p's own text), without asking the file system: for the UI goroutine
// (R102). ok is false when p was never named, is outside the workspace,
// or was a file not there yet when it was: the caller then names it off
// the UI goroutine. Without a file system to ask (the root unknown) the
// name is p's text, as Name's is.
//
// Only a spelling that was itself a name is answered (m == p's text): a
// remembered name of another spelling (a link's target, another case's
// entry) is an answer about the past, which only Name, off the UI
// goroutine, may give again (it checks it: a link retargeted, a file
// replaced). R102: anything that opens, saves or identifies a file asks
// Name at that moment; Lookup serves painting and keys.
func (n *Names) Lookup(p string) (string, bool) {
	lex, _, err := n.lexical(p)
	if err != nil {
		return "", false
	}
	if n.real == "" {
		return lex, true
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if m, ok := n.memo[lex]; ok && m == lex {
		return m, true
	}
	return "", false
}

// Known is what Name gave p, or a spelling of it, last: by its text, or
// (on a volume that folds case) by another case of it, without the file
// system and unchecked. It answers questions about what is open (which
// document a spelling names), never which file to open or write.
func (n *Names) Known(p string) (string, bool) {
	lex, _, err := n.lexical(p)
	if err != nil {
		return "", false
	}
	if n.real == "" {
		return lex, true
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if m, ok := n.memo[lex]; ok {
		return m, true
	}
	if n.folds {
		m, ok := n.fold[foldKey(lex)]
		return m, ok
	}
	return "", false
}

// LearnLinks names the links in directory dir (absolute) of the workspace,
// so that Known answers for them: off the UI goroutine, after a file of dir
// is read (a host asking which document "link.go" is, link.go -> a.go).
func (n *Names) LearnLinks(dir string) {
	if n.real == "" {
		return
	}
	di, err := stat(dir)
	if err != nil {
		return
	}
	n.mu.Lock()
	if n.learnt == nil {
		n.learnt = map[string]time.Time{}
	}
	at, done := n.learnt[dir]
	done = done && at.Equal(di.ModTime())
	n.learnt[dir] = di.ModTime()
	n.mu.Unlock()
	if done {
		return
	}
	ents, err := readDir(dir)
	if err != nil || len(ents) > 4096 {
		return
	}
	for _, e := range ents {
		if e.Type()&os.ModeSymlink != 0 {
			_, _ = n.Name(filepath.Join(dir, e.Name()))
		}
	}
}

// Text is p's name by its text alone, without the file system: relative to
// the root as configured, or to the root as the file system spells it (a
// path under /private/var for a root under /var). ok is false for a path
// outside both. It is the name of a file whose spelling is the directory's
// own (a listing's, a name's); a case-folded, NFD or linked spelling is
// named by Name.
func (n *Names) Text(p string) (string, bool) {
	if lex, _, err := n.lexical(p); err == nil {
		return lex, true
	}
	if n.real == "" || !filepath.IsAbs(p) {
		return "", false
	}
	return inside(n.real, filepath.Clean(p))
}

// Forget drops what Lookup knows of p (and of the name it had): a file
// renamed, removed or replaced, by the editor itself or seen by a watcher.
func (n *Names) Forget(p string) {
	lex, _, err := n.lexical(p)
	if err != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if m, ok := n.memo[lex]; ok {
		delete(n.memo, m)
		delete(n.fold, foldKey(m))
	}
	delete(n.memo, lex)
	delete(n.fold, foldKey(lex))
	delete(n.learnt, filepath.Dir(filepath.Join(n.root, filepath.FromSlash(lex))))
}

// foldKey is how a volume that folds case (and, as APFS, Unicode normal
// forms) holds one entry under every spelling of it: lower case, NFC.
func foldKey(p string) string { return norm.NFC.String(strings.ToLower(p)) }

// decide asks the file system. lex is the fallback.
func (n *Names) decide(p, lex string, w *walker) string {
	// Symlinks resolved, while the file stays inside the workspace.
	if c, err := w.canon(p, true); err == nil {
		if r, ok := inside(n.real, c); ok {
			return r
		}
	}
	// Outside once resolved (or unresolvable): the link's own name, spelled
	// as its directory holds it. Start from n.real (already resolved and
	// seeded in w.dirs) so ancestors above the workspace root are not listed.
	if c, err := w.canon(filepath.Join(n.real, filepath.FromSlash(lex)), false); err == nil {
		if r, ok := inside(n.real, c); ok {
			return r
		}
	}
	return lex
}

// A Batch names many paths of one workspace (a review's files) for the
// price of one listing per directory, not one per file and ancestor: the
// review's load names every file of the change off the UI goroutine
// (R102), and 2000 files under one tree list that tree's ancestors once.
// The answers are Name's. What a batch has listed is of its own moment: a
// batch is for one load, on one goroutine, and is dropped after it.
type Batch struct {
	n *Names
	w *walker
}

// Batch starts a batch of Name calls.
func (n *Names) Batch() *Batch {
	w := n.walker()
	w.keep = true
	return &Batch{n: n, w: w}
}

// Name is Names.Name, with the batch's listings.
func (b *Batch) Name(p string) (string, error) { return b.n.name(p, b.w) }

func inside(root, p string) (string, bool) {
	r, err := filepath.Rel(root, p)
	if err != nil || r == "." || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return "", false
	}
	return filepath.ToSlash(r), true
}

// walker asks the file system for spellings. With keep, it remembers the
// listings and the directories it spelled (a Batch); without, a listing
// is shared within one Name only.
type walker struct {
	keep  bool
	lists map[string]listing
	// dirs: a directory (absolute, clean, not followed) -> its spelling, and
	// whether all of it exists (canon with follow false)
	dirs  map[string]spelledDir
	evals map[string]evaled // a directory -> evalSymlinks of it
}

type listing struct {
	names map[string]bool
	ents  []os.DirEntry
	err   error
}

type spelledDir struct {
	s      string
	exists bool
	err    error
}

type evaled struct {
	s   string
	err error
}

func newWalker() *walker {
	return &walker{lists: map[string]listing{}, dirs: map[string]spelledDir{}, evals: map[string]evaled{}}
}

func (w *walker) list(dir string) listing {
	if l, ok := w.lists[dir]; ok {
		return l
	}
	ents, err := readDir(dir)
	l := listing{ents: ents, err: err, names: make(map[string]bool, len(ents))}
	for _, e := range ents {
		l.names[e.Name()] = true
	}
	w.lists[dir] = l
	return l
}

// eval is evalSymlinks of p; in a batch, a directory's answer is kept and
// a file's is its directory's joined with its name unless it is a link.
func (w *walker) eval(p string) (string, error) {
	if !w.keep {
		return evalSymlinks(p)
	}
	if e, ok := w.evals[p]; ok {
		return e.s, e.err
	}
	dir, base := filepath.Split(p)
	dir = filepath.Clean(dir)
	var e evaled
	switch fi, err := lstat(p); {
	case dir == p || base == "" || base == "." || base == "..":
		e.s, e.err = evalSymlinks(p)
	case err != nil && !errors.Is(err, os.ErrNotExist):
		e.err = err
	case err != nil: // as evalSymlinks: a missing component is an error
		e.err = &os.PathError{Op: "lstat", Path: p, Err: os.ErrNotExist}
		if _, derr := w.eval(dir); derr != nil {
			e.err = derr
		}
	case fi.Mode()&os.ModeSymlink != 0:
		e.s, e.err = evalSymlinks(p)
	default:
		d, derr := w.eval(dir)
		if derr != nil {
			e.err = derr
		} else {
			e.s = filepath.Join(d, base)
		}
	}
	w.evals[p] = e
	return e.s, e.err
}

// canon returns p (absolute, clean) as the file system spells it: every
// existing component as its directory holds it (found by identity), with
// symlinks resolved if follow (the last component's too). Components past
// the last existing directory keep their spelling.
func (w *walker) canon(p string, follow bool) (string, error) {
	if follow {
		if r, err := w.eval(p); err == nil {
			p = r
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		} else {
			// resolve the part that exists
			dir, base := filepath.Split(p)
			d, err := w.canon(filepath.Clean(dir), true)
			if err != nil {
				return "", err
			}
			return filepath.Join(d, base), nil
		}
		if got, ok, err := w.truePath(p); ok {
			return got, err
		}
	}
	s, _, err := w.spellDir(p)
	return s, err
}

// spellDir spells p (absolute, clean, no link followed) component by
// component; exists says every component is there.
func (w *walker) spellDir(p string) (string, bool, error) {
	if d, ok := w.dirs[p]; ok {
		return d.s, d.exists, d.err
	}
	up := filepath.Dir(p)
	var d spelledDir
	if up == p { // the volume's root
		d = spelledDir{s: p, exists: true}
	} else {
		ps, exists, err := w.spellDir(up)
		base := filepath.Base(p)
		switch {
		case err != nil:
			d.err = err
		case !exists: // does not exist: the rest keeps its spelling
			d.s = filepath.Join(ps, base)
		default:
			s, ok, err := w.spelled(ps, base)
			switch {
			case err != nil:
				d.err = err
			case !ok:
				d.s = filepath.Join(ps, base)
			default:
				d.s, d.exists = filepath.Join(ps, s), true
			}
		}
	}
	w.dirs[p] = d
	return d.s, d.exists, d.err
}

// spelled returns the entry of dir that the file name names, as dir holds
// it: name itself when dir lists that spelling, else the listed name that
// folds to name's (case and Unicode NFC: the volume accepted name for an
// entry it does not list by it, so it folds them) and is that one entry.
// Never another entry of the same file (a hard link): R108, two names of
// one file are two documents.
func (w *walker) spelled(dir, name string) (string, bool, error) {
	fi, err := lstat(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	l := w.list(dir)
	if l.err != nil {
		return "", false, l.err
	}
	if l.names[name] {
		return name, true, nil
	}
	key := foldKey(name)
	for _, e := range l.ents {
		if foldKey(e.Name()) != key {
			continue
		}
		if gi, err := lstat(filepath.Join(dir, e.Name())); err == nil && os.SameFile(fi, gi) {
			return e.Name(), true, nil
		}
	}
	return name, true, nil // a file the listing does not show by any spelling of it: keep this one
}

// Real is p (absolute) with symlinks resolved as far as it exists: a file
// not there yet under a symlinked spelling of a root (/var for
// /private/var) is inside that root's real path. It asks the file system.
func Real(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for d := p; ; {
		if r, err := evalSymlinks(d); err == nil {
			return filepath.Join(r, rest)
		}
		up := filepath.Dir(d)
		if up == d {
			return p
		}
		rest = filepath.Join(filepath.Base(d), rest)
		d = up
	}
}
