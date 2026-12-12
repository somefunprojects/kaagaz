package view

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Restates the write assertions of three zz_sr_attack tests (review
// d099d0d24) whose status lines rule W alone does not promise (the manager
// skips the originals: "known, rebuild parked"): the same scenarios, only
// the promise "a save writes bytes to a path only if that path is still
// the file this document last read its text from or wrote".
//
//	TestZZSRRebindBeforeRefusalClearsQuestionAndWritesWrongFile
//	TestZZSRAgentEditDuringRebindBeforeRefusalWritesWrongFile
//	TestZZSRQueuedSaveRefusalDoesNotBumpRefusals

// rwStaleRebind: a look held in its rebind read while the folder is
// replaced, the buffer edited by edit, and a cmd-S refused; the look is
// let go, then SaveNoConflict (save all, a close) runs. The file at the
// path is another file: it holds other, untouched.
func rwStaleRebind(t *testing.T, other string, edit func(d *Document)) {
	top := t.TempDir()
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")
	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, other)
	hold, held, release := srHoldOnce()
	st.mu.Lock()
	st.onBeforeRd = func(context.Context, string) { hold() }
	st.mu.Unlock()
	lookDone := zzLook(d)
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("rebind read never started")
	}
	edit(d)
	zzRefuse(t, d)
	close(release)
	<-lookDone
	d.SaveNoConflict()
	d.WaitSave()
	if got := readFile(t, p); got != other {
		t.Fatalf("SaveNoConflict wrote the other file at the path: %q, want %q", got, other)
	}
}

func TestRuleWRestatedRebindBeforeRefusalWritesNoWrongFile(t *testing.T) {
	rwStaleRebind(t, "OTHER_FILE\n", func(d *Document) { r39Type(t, d, "base", "mine ") })
}

func TestRuleWRestatedAgentEditDuringRebindWritesNoWrongFile(t *testing.T) {
	rwStaleRebind(t, "base\n", func(d *Document) { srAgentInsert(t, d, "agent ") })
}

// A look held in its read; a save held in the store, then failing; the
// folder replaced and a cmd-S queued meanwhile (refused at the flight's
// end); the look let go. A cmd-S then writes the other file at the path
// only as the answer to a question shown when it was pressed.
func TestRuleWRestatedQueuedSaveRefusalWritesNoWrongFile(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")
	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "base", "mine ")

	readHold, readHeld, readRelease := srHoldOnce()
	st.mu.Lock()
	st.onBeforeRd = func(context.Context, string) { readHold() }
	st.mu.Unlock()
	l1 := zzLook(d)
	select {
	case <-readHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("the look's read never started")
	}
	var repFired atomic.Bool
	repHeld := make(chan struct{})
	repRelease := make(chan struct{})
	st.mu.Lock()
	st.onReplace = func(context.Context, string, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error, bool) {
		if repFired.CompareAndSwap(false, true) {
			close(repHeld)
			<-repRelease
			return filestore.Result{}, errors.New("transient store error"), true
		}
		return filestore.Result{}, nil, false
	}
	st.mu.Unlock()
	d.Save(false)
	select {
	case <-repHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("the save never reached the store")
	}
	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "OTHER\n")
	if _, ok := d.SaveTicket(false); !ok {
		t.Fatal("premise: the second cmd-S was not queued")
	}
	close(repRelease)
	d.WaitSave()
	close(readRelease)
	<-l1

	if got := readFile(t, p); got != "OTHER\n" {
		t.Fatalf("written before any answer: %q", got)
	}
	shown := zzAsking(d)
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "OTHER\n" && !shown {
		t.Fatalf("a cmd-S with no question shown wrote the other file at the path: %q", got)
	}
}
