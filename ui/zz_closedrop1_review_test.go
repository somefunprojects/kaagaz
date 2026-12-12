package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type cd1GateReadStore struct {
	*memStore
	mu    sync.Mutex
	gates map[string]chan struct{}
}

func (s *cd1GateReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	var gate chan struct{}
	for suf, ch := range s.gates {
		if strings.HasSuffix(name, "/"+suf) {
			gate = ch
			break
		}
	}
	s.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return s.memStore.Read(ctx, name)
}

// BIG: closeReview discards the modal's named files BEFORE checking whether
// the review tab can actually close (ui/tabs.go:907-912). When b.go is dirty
// in the review, the user starts closing the review tab, c.go becomes dirty
// while the prompt is open, and the user answers Discard all, closeReview
// calls b.go.Discard() and then reopens the modal for c.go (leaving the review
// tab open). Cancelling that reopened modal loses b.go's unsaved text (its
// discard reload already replaced it from disk), violating Narrowing 1 and I3:
// nothing is thrown away until the tab closes.
func TestZZCloseDrop1ReviewPartialDiscardLosesTextOnNewlyDirtyFile(t *testing.T) {
	w, s, _ := newSearch(t)
	p := filepath.Join(w.cfg.Root, "b.go")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, []byte("\n// changed b\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	p2 := filepath.Join(w.cfg.Root, "c.go")
	if err := os.WriteFile(p2, []byte("package c\n// changed c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.settle()
	bTab, cTab := w.tabs["b.go"], w.tabs["c.go"]
	if bTab == nil || cTab == nil || w.reviewTab() == nil {
		t.Fatalf("premise: review did not hold b.go and c.go (b=%v c=%v rev=%v)", bTab != nil, cTab != nil, w.reviewTab() != nil)
	}
	agentEdit(t, bTab.doc.Buf)
	s.settle()
	if !strings.Contains(bTab.doc.Buf.Snapshot().Text().String(), "// agent\n") {
		t.Fatal("premise: b.go does not hold agent edit")
	}

	w.closeReview(s.h, w.whereIs(w.reviewTab()), w.reviewTab())
	s.frame()
	if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go: unsaved") {
		t.Fatalf("premise: review close modal %q", w.ModalText())
	}

	// c.go turns unsaved while the prompt is up.
	agentEdit(t, cTab.doc.Buf)
	s.settle()

	// Answer Discard all: review tab must NOT close because c.go was not in
	// the prompt, and because it did not close, b.go must NOT be discarded.
	s.tap("cmd-D")
	if !w.CloseModalOpen() || w.reviewTab() == nil {
		t.Fatalf("premise: review tab closed or modal did not reopen (open=%v rev=%v)", w.CloseModalOpen(), w.reviewTab() != nil)
	}
	// Cancel the reopened prompt.
	s.tap("esc")
	s.settle()
	bTab.doc.WaitSave()
	s.settle()

	got := bTab.doc.Buf.Snapshot().Text().String()
	if !strings.Contains(got, "// agent\n") {
		t.Fatalf("b.go lost its unsaved text even though the review tab did not close and the reopened prompt was cancelled: text=%q CloseState=%+v",
			got, bTab.doc.CloseState())
	}
	if cs := bTab.doc.CloseState(); cs.Kept != view.KeptUnsaved {
		t.Fatalf("b.go CloseState = %+v, want KeptUnsaved", cs)
	}
}

// BIG (regression vs editor): closeReview only calls t.doc.Discard() when
// t.doc.CloseState().Unsaved() is true (ui/tabs.go:908). A clean file in the
// review tab that was deleted on disk has DiskConflict=true and Unsaved()=false
// (KeptClean). onlyIn() still asks about it via closeAsks(), so Discard all
// skips Discard(), recurses into closeReview(), and reopens the modal forever;
// the review tab can never be closed with Discard all.
func TestZZCloseDrop1ReviewDeletedFileDiscardAllClosesReview(t *testing.T) {
	w, s, _ := newSearch(t)
	p := filepath.Join(w.cfg.Root, "b.go")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, []byte("\n// changed b\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.settle()
	bTab := w.tabs["b.go"]
	if bTab == nil || w.reviewTab() == nil {
		t.Fatalf("premise: review did not hold b.go (b=%v rev=%v)", bTab != nil, w.reviewTab() != nil)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	bTab.doc.CheckDisk()
	bTab.doc.WaitSave()
	s.settle()
	if cs := bTab.doc.CloseState(); !cs.DiskConflict || cs.Unsaved() {
		t.Fatalf("premise: want clean deleted-on-disk (DiskConflict=true, Unsaved=false), got %+v", cs)
	}

	w.closeReview(s.h, w.whereIs(w.reviewTab()), w.reviewTab())
	s.frame()
	if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go: deleted on disk") {
		t.Fatalf("premise: modal did not ask about deleted b.go: %q", w.ModalText())
	}

	s.tap("cmd-D")
	if w.CloseModalOpen() || w.reviewTab() != nil {
		t.Fatalf("Discard all on review tab with deleted-on-disk b.go failed to close: modalOpen=%v reviewOpen=%v modal=%q",
			w.CloseModalOpen(), w.reviewTab() != nil, w.ModalText())
	}
}

// BIG (regression vs editor): when a closed review still holds b.go and b.go
// is clean + deleted on disk (DiskConflict=true, Unsaved=false), closing b.go's
// file tab with Discard all drops the tab and enters release(t, true)
// (ui/buffers.go:362). Because release checks t.doc.CloseState().Unsaved()
// instead of !docClean(t.doc), it skips t.doc.Discard(), leaving the hidden
// document with DiskConflict=true. A subsequent MayClose() then refuses and
// prompts again about a file the person already closed with Discard all.
func TestZZCloseDrop1ClosedReviewDeletedTabDiscardAllClearsMayClose(t *testing.T) {
	w, s, _ := newSearch(t)
	p := filepath.Join(w.cfg.Root, "b.go")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, []byte("\n// changed b\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.settle()
	bTab, rv := w.tabs["b.go"], w.reviewTab()
	if bTab == nil || rv == nil {
		t.Fatalf("premise: review did not hold b.go (b=%v rev=%v)", bTab != nil, rv != nil)
	}
	s.open("b.go")
	s.settle()
	// Close the review tab (still holds b.go hidden in the background).
	w.closeReview(s.h, w.whereIs(rv), rv)
	s.frame()
	if w.CloseModalOpen() || w.reviewTab() != nil {
		t.Fatalf("premise: closing review asked or failed: %q", w.ModalText())
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	bTab.doc.CheckDisk()
	bTab.doc.WaitSave()
	s.settle()
	if cs := bTab.doc.CloseState(); !cs.DiskConflict || cs.Unsaved() {
		t.Fatalf("premise: want DiskConflict=true, Unsaved=false, got %+v", cs)
	}

	if err := w.CloseFile(s.h, "b.go"); err != errAsking {
		t.Fatalf("premise: CloseFile = %v, want errAsking", err)
	}
	s.frame()
	if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go: deleted on disk") {
		t.Fatalf("premise: modal = %q", w.ModalText())
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if w.CloseModalOpen() || w.fileTab(bTab) != nil {
		t.Fatalf("premise: file tab did not close on Discard all: modalOpen=%v tabOpen=%v", w.CloseModalOpen(), w.fileTab(bTab) != nil)
	}
	// Hidden b.go was discarded by the tab close; MayClose should not ask again.
	s.settle()
	if !w.MayClose() {
		t.Fatalf("MayClose refused after closed-review deleted tab was closed with Discard all: modal=%q cs=%+v",
			w.ModalText(), bTab.doc.CloseState())
	}
}

// SMALL: closing a file tab with Discard all over a hung reload closes the tab
// immediately, but release(t, true) never marks t.doc as discarded before
// spawning t.doc.Close() in w.loader (ui/buffers.go:397). Document.Close()
// sees discardedFlightRunning()==false and blocks in d.WaitSave() forever while
// the hung read hasn't answered, leaking the loader goroutine and open dir FD.
func TestZZCloseDrop1TabDiscardAllOverHungReloadDoesNotBlockDocClose(t *testing.T) {
	var st *cd1GateReadStore
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\n",
	}, "a.go", func(c *Config) {
		st = &cd1GateReadStore{memStore: c.Store.(*memStore), gates: map[string]chan struct{}{}}
		c.Store = st
	})
	s.settle()
	s.typ("// mine a\n")
	s.frame()
	da := w.DocumentOf("a.go")

	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	st.mu.Lock()
	st.gates["a.go"] = gate
	st.mu.Unlock()

	if !da.Reload() {
		t.Fatal("premise: Reload did not start")
	}
	if err := w.CloseFile(s.h, "a.go"); err != errAsking {
		t.Fatalf("premise: CloseFile = %v, want errAsking", err)
	}
	s.frame()
	if !w.CloseModalOpen() {
		t.Fatal("premise: close modal did not open")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if w.tabs["a.go"] != nil || w.CloseModalOpen() {
		t.Fatalf("premise: tab did not close: tab=%v modal=%v", w.tabs["a.go"] != nil, w.CloseModalOpen())
	}

	done := make(chan struct{})
	go func() {
		w.loaders.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("released document's Close() blocked in WaitSave() on the hung reload after tab Discard all")
	}
}
