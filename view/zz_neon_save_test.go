package view

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// unknownOutcomeStore writes the bytes to disk via Local.Replace on the first
// save, then returns filestore.ErrUnknownOutcome (and fails Reads while offline)
// as if the store lost the connection right after the write landed.
type unknownOutcomeStore struct {
	filestore.Local
	mu       sync.Mutex
	failNext bool
	offline  bool
}

func (u *unknownOutcomeStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	u.mu.Lock()
	off := u.offline
	u.mu.Unlock()
	if off {
		return nil, filestore.Identity{}, filestore.ErrUnknownOutcome
	}
	return u.Local.Read(ctx, name)
}

func (u *unknownOutcomeStore) Replace(ctx context.Context, name string, expect filestore.Expect, new filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	res, err := u.Local.Replace(ctx, name, expect, new, content, opt)
	if err != nil {
		return res, err
	}
	u.mu.Lock()
	fail := u.failNext
	u.failNext = false
	if fail {
		u.offline = true
	}
	u.mu.Unlock()
	if fail {
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return res, nil
}

func (u *unknownOutcomeStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return func() {}, nil
}

// Promise: "is never shown something as saved that is not."
//
// If a save lands on disk but the store returns ErrUnknownOutcome, the person
// edits further, and a subsequent CheckDisk sees the in-doubt save on disk,
// Document.look marks d.seen = id and d.state = SaveSaved while markSavedIfSame
// returns false (because the buffer moved on). d.savedRev stays at the older
// revision 0 and d.ext.haveBase stays false. Undoing back to revision 0 then
// makes Modified() and Unwritten() false and Notes() say "saved", even though
// disk holds revision 1 ("v1\n") and the buffer holds revision 0 ("v0\n").
func TestZZNeonUnknownOutcomeUndoShowsSavedForWrongText(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.go")
	writeFile(t, p, "v0\n", 0o644)

	u := &unknownOutcomeStore{failNext: true}
	x := openFile(t, u, p)

	// Edit 1 (group 1): "v0\n" -> "v1\n"
	cs1, err := change.New(len("v0\n"), change.Replace{Start: 0, End: len("v0\n"), Text: "v1\n"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := x.doc.Buf.Apply(buffer.Tx{
		Actor:   Human,
		Base:    0,
		Changes: cs1,
		Group:   buffer.GroupNew,
	})
	if err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("edit 1: %v %+v", err, res)
	}

	// Save: bytes "v1\n" land on disk, but store returns ErrUnknownOutcome.
	x.doc.Save(false)
	x.doc.WaitSave()
	if got := readFile(t, p); got != "v1\n" {
		t.Fatalf("disk = %q, want %q", got, "v1\n")
	}

	// Edit 2 (group 2): "v1\n" -> "v2\n"
	cs2, err := change.New(len("v1\n"), change.Replace{Start: 0, End: len("v1\n"), Text: "v2\n"})
	if err != nil {
		t.Fatal(err)
	}
	res, err = x.doc.Buf.Apply(buffer.Tx{
		Actor:   Human,
		Base:    res.Rev,
		Changes: cs2,
		Group:   buffer.GroupNew,
	})
	if err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("edit 2: %v %+v", err, res)
	}

	// Connection returns; CheckDisk sees "v1\n" on disk and matches it against d.inDoubt.
	u.mu.Lock()
	u.offline = false
	u.mu.Unlock()
	x.doc.CheckDisk()

	// Person undoes Edit 2 ("v1\n") and Edit 1 ("v0\n").
	if _, err := x.doc.Hist.Undo(Human); err != nil {
		t.Fatalf("undo 1: %v", err)
	}
	if _, err := x.doc.Hist.Undo(Human); err != nil {
		t.Fatalf("undo 2: %v", err)
	}
	if got := x.ed.Text(); got != "v0\n" {
		t.Fatalf("buffer after two undos = %q, want %q", got, "v0\n")
	}

	// Disk still has "v1\n", buffer has "v0\n": it MUST NOT report saved/unmodified.
	notes, _ := x.ed.Notes()
	if !x.doc.Modified() || !x.doc.Unwritten() || notes == "saved" {
		t.Fatalf("buffer holds %q while disk holds %q, yet Modified=%v Unwritten=%v Notes=%q",
			x.ed.Text(), readFile(t, p), x.doc.Modified(), x.doc.Unwritten(), notes)
	}
}
