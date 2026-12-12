package filestore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"syscall"
)

// ---- R109: a document's write identity is (held directory, name) ---------
//
// A document opened from the local disk holds its parent directory open
// (DirHandle) from the read that opened it, and every later read, stat and save
// of it goes through that descriptor (At, carried in the context): never a
// path resolved again between a check and the act. Where checks whether
// the path the person sees still names that directory and entry; the
// document decides what a difference means (view: moved, removed, gone).
// Design: notes/design/r109-save-identity.md.

// DirHandle is a directory held open: one per directory in this process, shared
// and counted. Every operation that uses its descriptor holds a reference
// for its whole length (Acquire / Release), so the descriptor is never
// closed, and its number never reused, under a running save (review B1).
type DirHandle struct {
	l        Local
	s        sys
	fd       int
	dev, ino uint64
	path     string // as resolved when first held: messages only
	refs     int    // dirs.mu
}

type dirKey struct {
	s        sys
	dev, ino uint64
}

var dirs = struct {
	mu sync.Mutex
	m  map[dirKey]*DirHandle
}{m: map[dirKey]*DirHandle{}}

// ErrTooManyDirs: holding one more directory would pass the budget (half
// the open-file limit): the document opens without a handle.
var ErrTooManyDirs = errors.New("too many folders open")

// ErrNoFolder is why a read on a local disk bound no folder: there is no
// folder at the path (Binder.Take; a store that binds nothing says nil).
var ErrNoFolder = errors.New("no folder at the path")

// maxDirs is the budget of held directories; set from the open-file limit
// (dir_unix.go). A variable for tests.
var maxDirs = dirBudget()

// HeldDirs is the number of directories held now (tests, diagnostics).
func HeldDirs() int {
	dirs.mu.Lock()
	defer dirs.mu.Unlock()
	return len(dirs.m)
}

// hold takes over t.D (closed here when an equal Dir is already held) and
// returns the shared Dir with one more reference.
func (l Local) hold(s sys, t target) (*DirHandle, error) {
	st, err := s.Fstat(t.D)
	if err != nil {
		s.Close(t.D)
		return nil, err
	}
	k := dirKey{s, st.dev, st.ino}
	dirs.mu.Lock()
	if d := dirs.m[k]; d != nil {
		d.refs++
		dirs.mu.Unlock()
		s.Close(t.D) // outside the lock (review S8)
		return d, nil
	}
	if len(dirs.m) >= maxDirs {
		dirs.mu.Unlock()
		s.Close(t.D)
		return nil, fmt.Errorf("%w (%d)", ErrTooManyDirs, maxDirs)
	}
	d := &DirHandle{l: l, s: s, fd: t.D, dev: st.dev, ino: st.ino, path: t.dir, refs: 1}
	dirs.m[k] = d
	dirs.mu.Unlock()
	return d, nil
}

// Acquire takes one more reference; false when the Dir was released to
// nothing (its descriptor closed).
func (d *DirHandle) Acquire() bool {
	if d == nil {
		return false
	}
	dirs.mu.Lock()
	defer dirs.mu.Unlock()
	if d.refs <= 0 {
		return false
	}
	d.refs++
	return true
}

// Release drops one reference; the last closes the descriptor.
func (d *DirHandle) Release() {
	if d == nil {
		return
	}
	dirs.mu.Lock()
	d.refs--
	last := d.refs == 0
	if last {
		k := dirKey{d.s, d.dev, d.ino}
		if dirs.m[k] == d {
			delete(dirs.m, k)
		}
	}
	dirs.mu.Unlock()
	if last {
		d.s.Close(d.fd)
	}
}

// Path is the directory's path when it was first held (messages only).
func (d *DirHandle) Path() string { return d.path }

// At is a document's write identity: its held directory and its name in
// it. The zero At is none.
type At struct {
	Dir  *DirHandle
	Base string
}

// Valid reports whether a is an identity.
func (a At) Valid() bool { return a.Dir != nil }

// Acquire takes a reference on a's Dir for one operation.
func (a At) Acquire() bool { return a.Dir.Acquire() }

// Release drops it.
func (a At) Release() { a.Dir.Release() }

// String: the held path, for messages.
func (a At) String() string {
	if a.Dir == nil {
		return ""
	}
	return filepath.Join(a.Dir.path, a.Base)
}

func (a At) target() target { return target{D: a.Dir.fd, dir: a.Dir.path, b: a.Base} }

type atKey struct{}
type bindKey struct{}
type noLinksKey struct{}

// NoLinks returns ctx asking Local's Read to resolve the name by path with
// no link followed anywhere: every folder from the root (or Root) and the
// name itself are opened with O_NOFOLLOW, and a link anywhere refuses the
// read (ErrOtherFile). Rule W's reopen of a removed folder reads this way.
func NoLinks(ctx context.Context) context.Context {
	return context.WithValue(ctx, noLinksKey{}, true)
}

func noLinksFrom(ctx context.Context) bool {
	v, _ := ctx.Value(noLinksKey{}).(bool)
	return v
}

// WithAt returns ctx carrying a: Local's Read, Stat and Replace of a name
// then go through a's descriptor and name, and the name is used only in
// messages. The caller holds a reference on a for as long as ctx is used.
func WithAt(ctx context.Context, a At) context.Context {
	if !a.Valid() {
		return ctx
	}
	return context.WithValue(ctx, atKey{}, a)
}

func atFrom(ctx context.Context) (At, bool) {
	a, ok := ctx.Value(atKey{}).(At)
	return a, ok && a.Valid()
}

// Binder receives the identity a Local Read (or a Replace that created the
// file) resolved: the read and the handle are one resolution, so nothing
// can be swapped between them (review round 5, TOCTOU at open).
type Binder struct {
	mu  sync.Mutex
	at  At
	err error
}

// Bind returns ctx asking the store to bind, and the Binder.
func Bind(ctx context.Context) (context.Context, *Binder) {
	b := &Binder{}
	return context.WithValue(ctx, bindKey{}, b), b
}

func binderFrom(ctx context.Context) *Binder {
	b, _ := ctx.Value(bindKey{}).(*Binder)
	return b
}

func (b *Binder) set(a At, err error) {
	b.mu.Lock()
	old := b.at
	b.at, b.err = a, err
	b.mu.Unlock()
	old.Release() // a second resolution (a retry) replaces the first
}

// Take returns the bound identity with its reference (the caller's to
// release), or the reason none was bound (nil: the store binds nothing,
// not a local disk).
func (b *Binder) Take() (At, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, err := b.at, b.err
	b.at = At{}
	return a, err
}

// Place is what the path the person sees names now, against a's identity.
type Place uint8

const (
	Same    Place = iota // the path lands in a's directory and entry
	Moved                // a's directory is alive, the path names another
	Removed              // a's directory was removed (empty, unlinked)
	Gone                 // a's directory cannot be looked at (volume gone)
)

func (p Place) String() string {
	return [...]string{"same", "moved", "removed", "gone"}[p]
}

// Where compares the entry name resolves to now with a. Any doubt (an
// error resolving name other than its absence) is Moved, never Same
// (review S8). The caller holds a reference on a.
func (a At) Where(name string) (Place, error) {
	d := a.Dir
	s := d.s
	if _, err := s.Fstat(d.fd); err != nil {
		return Gone, err
	}
	t, err := d.l.resolve(s, name)
	if err == nil {
		st, err2 := s.Fstat(t.D)
		same := err2 == nil && st.dev == d.dev && st.ino == d.ino && sameName(s, d.fd, a.Base, t.b)
		s.Close(t.D)
		if same {
			return Same, nil
		}
	} else if !errors.Is(err, syscall.ENOENT) {
		return d.placeAway(), err
	}
	return d.placeAway(), nil
}

func (d *DirHandle) placeAway() Place {
	if dirRemoved(d.s, d.fd) {
		return Removed
	}
	return Moved
}

// sameName: one entry of one directory: the same name, or two spellings
// of one file there (a volume that folds case or Unicode).
func sameName(s sys, D int, a, b string) bool {
	if a == b {
		return true
	}
	sa, ea := s.Fstatat(D, a)
	sb, eb := s.Fstatat(D, b)
	return ea == nil && eb == nil && sa.sameFile(sb)
}

// AtFrom is the identity ctx carries (WithAt), if any.
func AtFrom(ctx context.Context) (At, bool) { return atFrom(ctx) }
