package view

import "github.com/somefunprojects/kaagaz/internal/fileid"

// SetEntry records where the document's file is (fileid.Entry: the path
// resolved and the directory entry it lands in, its parent's identity and
// its final name), as its opener resolved it off the UI goroutine when it
// read the file. A save that is to write the file the person opened
// checks, at the moment of writing, that the path still lands in that
// entry (the R106 save record): a retargeted link or a folder swapped for
// a link moves it; a replace by rename (ours, git checkout, a formatter)
// does not, so nothing here changes with a save or an outside replace.
func (d *Document) SetEntry(e fileid.Entry) {
	d.mu.Lock()
	d.fileEntry = e
	d.mu.Unlock()
}

// Entry is what SetEntry recorded; ok is false when nothing was (a
// scratch document, another store's file, one that could not be
// resolved).
func (d *Document) Entry() (fileid.Entry, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fileEntry, d.fileEntry.Real != ""
}
