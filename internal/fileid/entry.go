package fileid

import (
	"os"
	"path/filepath"

	"golang.org/x/text/unicode/norm"
)

// Entry is where a file is, as a save must find it again (R108; the R106
// save record): the path resolved (every link followed, each name spelled
// as its directory lists it) and the directory entry it lands in, its
// parent directory's identity (Dev, Ino) and its final name. It is the
// document's identity: two paths are one document when they resolve to
// one entry now, never by the file's inode. A save goes to the file the
// person opened when the path, resolved at the moment of writing, lands in
// the same entry. A replace by rename (a save of ours, git checkout, a
// formatter) keeps the entry, as a file's own inode does not; a link
// retargeted or a folder swapped for a link does not.
type Entry struct {
	Real     string
	Dev, Ino uint64 // the parent directory's
	Name     string
}

// EntryOf resolves p (absolute) now: off the UI goroutine. Real is p with
// every link followed and each name spelled as its directory lists it
// (R108: the spelling folded as the volume folds case and Unicode, so two
// spellings of one entry give one Entry). ok is false when it cannot be
// resolved (not there, unreadable, a link loop): no entry is known.
func EntryOf(p string) (Entry, bool) { return entryOf(p, newWalker()) }

// EntryOf is the package's EntryOf with the root's spelling known (the
// walker Name uses): a path under the root lists none of the directories
// above it (a wide temp or home directory), only those below.
func (n *Names) EntryOf(p string) (Entry, bool) { return entryOf(p, n.walker()) }

func entryOf(p string, w *walker) (Entry, bool) {
	if _, err := stat(p); err != nil {
		return Entry{}, false
	}
	real, err := w.canon(filepath.Clean(p), true)
	if err != nil {
		return Entry{}, false
	}
	di, err := stat(filepath.Dir(real))
	if err != nil {
		return Entry{}, false
	}
	dev, ino, ok := devIno(di)
	if !ok {
		return Entry{}, false
	}
	return Entry{Real: real, Dev: dev, Ino: ino, Name: filepath.Base(real)}, true
}

// Lands is the entry a write to p (absolute) would land in now: p's own
// (EntryOf) when its file is there, else the entry named by p's final name
// in its directory, the directory resolved (a file gone, to be written
// again where it was). ok is false when not even the directory resolves.
// Off the UI goroutine.
func (n *Names) Lands(p string) (Entry, bool) {
	w := n.walker()
	if e, ok := entryOf(p, w); ok {
		return e, true
	}
	if fi, err := lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return Entry{}, false // a link to nothing: where a write lands is not this name's entry
	}
	dir, err := w.canon(filepath.Dir(filepath.Clean(p)), true)
	if err != nil {
		return Entry{}, false
	}
	di, err := stat(dir)
	if err != nil {
		return Entry{}, false
	}
	dev, ino, ok := devIno(di)
	if !ok {
		return Entry{}, false
	}
	base := filepath.Base(p)
	return Entry{Real: filepath.Join(dir, base), Dev: dev, Ino: ino, Name: base}, true
}

// SameEntry reports whether a and b are one directory entry: the same
// directory (its device and inode) and the same name, spelled as this
// volume tells names apart (another case, another Unicode form of one name
// is one entry on a volume that folds them).
func (n *Names) SameEntry(a, b Entry) bool {
	if a.Dev != b.Dev || a.Ino != b.Ino {
		return false
	}
	if a.Name == b.Name {
		return true
	}
	if n.folds {
		return foldKey(a.Name) == foldKey(b.Name)
	}
	return norm.NFC.String(a.Name) == norm.NFC.String(b.Name)
}
