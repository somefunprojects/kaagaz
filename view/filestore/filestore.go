// Package filestore is the one door between the editor and wherever files
// live. The view and cmd/dt read, write and watch files only through Store,
// so a file on another machine needs a new Store, not a new editor. Local is
// the only implementation.
//
// The rule is R39 (view/DECISIONS.md, "the save rule"): the only mutation
// is Replace, an atomic write (a complete temporary file renamed over the
// name) that is conditional on the content hash the caller was shown; a
// save that cannot be made atomically is refused with the reason; no
// completed step is ever undone. A writer that changes the file between
// the last look and the rename loses those bytes (accepted by R39). A
// killed save is not recovered (R43): what it leaves (its temporary file)
// is deleted when the file is next opened, never offered as text (R34).
package filestore

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"time"
)

// Hash is the SHA-256 of a file's bytes: the only proof of content.
type Hash = [sha256.Size]byte

// Kind is what a name holds.
type Kind uint8

const (
	Absent Kind = iota
	Regular
	Dir
	Symlink
	FIFO
	Socket
	Device
	Other
)

func (k Kind) String() string {
	return [...]string{"nothing", "a regular file", "a directory", "a symbolic link", "a FIFO", "a socket", "a device", "not a regular file"}[min(k, Other)]
}

// Identity says which content a name held when it was looked at. Two
// identities with equal hashes are the same content. Every other field is a
// hint: it can say "look again", never "nothing happened".
type Identity struct {
	Exists  bool
	Size    int64
	ModTime time.Time
	Mode    fs.FileMode // permission bits
	Hash    Hash
	Hashed  bool // Hash is set (Read and Replace set it; Stat does not)

	// More hints, compared by SameHints.
	Kind       Kind
	Dev, Ino   uint64
	ChangeTime time.Time
	Bits       uint32 // mode bits including set-id and sticky
	UID, GID   uint32
	Flags      uint32
	Nlink      uint64

	// Entry is where the name resolved to (Local and stores on it; zero
	// from a store that gives none), set also when nothing is there (a new
	// file: its folder and name). Not a hint: SameHints leaves it out.
	Entry Entry

	// Linked: the name's last component was a symbolic link, followed to
	// the file (Local; false from a store that gives no entries). A read
	// through a link is never a base (rule W: a link asks).
	Linked bool
}

// SameContent reports whether a and b certainly name the same content: both
// missing, or both hashed with equal hashes. Size and time alone never
// count: a program that rewrites a file to the same length and puts its
// time back has still changed it.
func (a Identity) SameContent(b Identity) bool {
	if a.Exists != b.Exists {
		return false
	}
	if !a.Exists {
		return true
	}
	return a.Hashed && b.Hashed && a.Hash == b.Hash
}

// SameHints reports whether nothing that stat can see differs between a
// and b. True is only a reason not to read the file again yet.
func (a Identity) SameHints(b Identity) bool {
	a.Hash, a.Hashed, b.Hash, b.Hashed = Hash{}, false, Hash{}, false
	a.Entry, b.Entry = Entry{}, Entry{} // not a hint (Stat gives none); a retarget changes Dev and Ino anyway
	return a == b
}

// Expect is the condition of a Replace: the content the caller was shown.
// There is no "any".
type Expect struct {
	Absent bool // the name held nothing
	Hash   Hash // else: the hash of what it held
	// Entry, if set: the name still resolves to this directory entry (the
	// file the caller was shown), else ErrOtherFile. A store that gives
	// entries checks it; one that is given an entry and cannot check it
	// refuses with ErrEntryUnchecked, never writes blind.
	Entry Entry
	// Exclusive: only create, atomically in the kernel. Anything at the
	// name (a file, a link, followed or not) refuses with ErrOtherFile and
	// nothing is written. Given only to a store that says it can
	// (ExclusiveCreator); Absent goes with it. Rule W for a document that
	// has read or written no file (R109 amendment, 2026-12-03).
	Exclusive bool
}

// ExclusiveCreator is a Store's capability: Replace with Expect.Exclusive
// creates the file only if nothing is at the name, in one kernel call (an
// exclusive rename or link), never a look and then a rename. A store
// without it is never asked to (the editor asks the person instead).
type ExclusiveCreator interface {
	CreatesExclusively() bool
}

// CreatesExclusively reports whether s promises Expect.Exclusive.
func CreatesExclusively(s Store) bool {
	c, ok := s.(ExclusiveCreator)
	return ok && c.CreatesExclusively()
}

// Expect returns the condition "the file still holds what id describes".
// It reports false for an identity that has no hash (one from Stat).
func (a Identity) Expect() (Expect, bool) {
	if !a.Exists {
		return Expect{Absent: true, Entry: a.Entry}, true
	}
	return Expect{Hash: a.Hash, Entry: a.Entry}, a.Hashed
}

// Entry is a directory entry: where a name resolved to, through every
// symbolic link: the folder's (Dev, Ino), the final name in it, and the
// real path, which confirms the pair. A file replaced by rename (the
// editor's saves, git checkout, formatters) gets a new inode and keeps its
// entry; a name whose folder link was retargeted resolves to another
// entry. The zero Entry names nothing (a store that gives none).
type Entry struct {
	Dev, Ino uint64 // the folder's
	Name     string // the final name in it
	Path     string // the real path, as it was resolved (said in a refusal)
}

// IsZero reports whether e names nothing.
func (e Entry) IsZero() bool { return e == Entry{} }

// Same reports whether e and o are one entry: the same folder and name.
// The path is what was said of it, not compared (a bind mount or a
// different spelling of one folder is still that folder).
func (e Entry) Same(o Entry) bool { return e.Dev == o.Dev && e.Ino == o.Ino && e.Name == o.Name }

// How says by which route a Replace put the content under the name.
type How uint8

const (
	Already     How = iota // the name already held the new content; only synced
	Renamed                // rename of a complete temporary file over the name
	Created                // the name held nothing
	Overwritten            // bytes overwritten in place: not atomic (Options.Overwrite)
)

// Options of a Replace.
type Options struct {
	// Overwrite allows the non-atomic route when the file cannot be
	// replaced (other hard links, another owner, a directory that cannot be
	// written, an ACL that forbids it): its bytes are overwritten in place.
	// A crash or another writer during the overwrite can leave a mixture
	// under the name, and no copy is kept (R43). It is never chosen without
	// this option, and it is conditional on Expect like every Replace.
	Overwrite bool
}

// Result of a Replace that put the new content under the name.
type Result struct {
	// Now is the file under the name when the call ended. It is Hashed only
	// if the file was read back after the last step and held the new
	// content: then its hints belong to that content.
	Now Identity
	How How
	// ChangedSince: the name no longer held the new content when it was
	// read back (another program wrote after the commit), or the read back
	// failed. The caller must read the file.
	ChangedSince bool
	// Durable: the content and the name were flushed to the device.
	Durable bool
}

// Typed refusals. Unless stated the name and its attributes are untouched
// and nothing was left behind. Each matches its sentinel with errors.Is.
var (
	// ErrChanged: the name does not hold the expected content.
	ErrChanged = errors.New("file changed since it was last read")
	// ErrReadOnly: the user may not write the file. It is never replaced
	// or overwritten to get around that.
	ErrReadOnly = errors.New("file is read-only")
	// ErrNotRegular: the name holds a directory, FIFO, socket or device.
	ErrNotRegular = errors.New("not a regular file")
	// ErrUnreadable: the file cannot be read, so a change could not be
	// noticed.
	ErrUnreadable = errors.New("file cannot be read")
	// ErrNeedsOverwrite: the file cannot be replaced atomically; only
	// Options.Overwrite can write it.
	ErrNeedsOverwrite = errors.New("file cannot be replaced, only overwritten in place")
	// ErrNoSpace: no room for the new content.
	ErrNoSpace = errors.New("no space for the new content")
	// ErrDamaged: an overwrite in place began and did not finish. The only
	// refusal after bytes under the name changed. No copy is kept (R43):
	// the text is the caller's to save again.
	ErrDamaged = errors.New("overwrite in place did not finish; the file may be damaged")
	// ErrTorn: the file kept changing while it was read.
	ErrTorn = errors.New("file kept changing while it was read")
	// ErrContentMismatch: the content does not have the hash the caller
	// named.
	ErrContentMismatch = errors.New("content does not match its hash")
	// ErrUnknownOutcome: the store cannot say whether the write happened
	// (a lost connection). Local never returns it. The caller remembers
	// the write's hash and decides when it next reads the file.
	ErrUnknownOutcome = errors.New("the outcome of the save is unknown")
	// ErrNoWatch reports a Store that cannot notify of changes.
	ErrNoWatch = errors.New("filestore: change notification not supported")
	// ErrOutside reports a path that resolves outside Local.Root.
	ErrOutside = errors.New("outside workspace")
	// ErrOtherFile: the name no longer resolves to the directory entry the
	// caller read (Expect.Entry): a folder link was retargeted, the name
	// points elsewhere. Nothing is written.
	ErrOtherFile = errors.New("now points to a different file")
	// ErrEntryUnchecked: Replace was given an entry it cannot check (a
	// store over a medium without directory entries). Nothing is written.
	ErrEntryUnchecked = errors.New("cannot check which file the name points to; not written")
)

// ChangedError is ErrChanged with what was found.
type ChangedError struct {
	Name string
	Now  Identity // what the name holds, as far as known (not always hashed)
	Note string
}

func (e *ChangedError) Error() string {
	s := e.Name + ": " + ErrChanged.Error()
	if e.Note != "" {
		s += " (" + e.Note + ")"
	}
	return s
}
func (e *ChangedError) Unwrap() error { return ErrChanged }

// RefusedError is any other typed refusal: Kind is its sentinel, Why the
// reason for the user.
type RefusedError struct {
	Name string
	Kind error
	Why  string
	Err  error // the cause, if a system call failed
}

func (e *RefusedError) Error() string {
	s := e.Name + ": " + e.Kind.Error()
	if e.Why != "" {
		s += " (" + e.Why + ")"
	}
	if e.Err != nil {
		s += fmt.Sprintf(": %v", e.Err)
	}
	return s
}
func (e *RefusedError) Unwrap() []error { return []error{e.Kind, e.Err} }

// Store is the file access the editor needs. Implementations must be safe
// for concurrent use; every call may block for as long as the medium takes,
// so the view never calls one on its event path.
type Store interface {
	// Read returns the file's bytes and its identity. A missing file is not
	// an error: it reads as no bytes with Exists false. Anything that is
	// not a regular file is refused before it is opened (ErrNotRegular),
	// so a FIFO or a device never blocks a read.
	Read(ctx context.Context, name string) ([]byte, Identity, error)
	// Stat returns the identity without the content hash: hints only.
	Stat(ctx context.Context, name string) (Identity, error)
	// Replace puts content, whose hash is new, under name if and only if
	// the name still holds what expect says. It is the only mutation.
	// Refusals are typed (see the Err values); how the replacement is made
	// and what windows remain is the implementation's to state (see
	// Local.Replace).
	Replace(ctx context.Context, name string, expect Expect, new Hash, content []byte, opt Options) (Result, error)
	// RemoveLeftovers deletes what killed saves of name left behind (a
	// temporary file that never got the name). The editor calls it when it
	// opens the file. A killed save is not recovered and nothing it left is
	// ever offered as text (R34, R43).
	RemoveLeftovers(ctx context.Context, name string) error
	// Watch calls fn (on another goroutine) some time after the file's
	// identity changes, until cancel is called. It returns ErrNoWatch if
	// the store cannot do that.
	Watch(name string, fn func(Identity)) (cancel func(), err error)
}
