package embed

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Final adversarial R95 review (e72cc4e6): failing tests only.

// BIG 2b (Never #2 — Wrong bytes saved / false ClosedSaved):
// End-to-end through RequestClose + close modal Save all + DiscardAll:
// When Save all's Store.Replace fails (disk full) and DiscardAll runs while
// the save is in flight, FlightDiscard reloads the old disk bytes and advances
// SavedRev >= rev. SaveDocs returns FileSaved, chooseClose sees docClean()==true
// and emits OutcomeSaved, and RequestClose closes the editor reporting
// ClosedSaved to OnCloseOutcome even though the user's edits were NEVER saved
// to disk.
func TestZZR95FinalRequestCloseSaveAllNeverReportsClosedSavedWhenSaveFailsAndDiscards(t *testing.T) {
	base := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
	})
	inReplace := make(chan struct{}, 1)
	releaseReplace := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseReplace) })

	st := &hookStore{
		memStore: base,
		onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
			if strings.HasSuffix(name, "/a.go") {
				select {
				case inReplace <- struct{}{}:
				default:
				}
				<-releaseReplace
				return filestore.Result{}, errors.New("disk full")
			}
			return base.Replace(ctx, name, expect, h, content, o)
		},
	}

	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      2 * time.Second,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// unsaved edit\n")
	r.state("dirty", func(s State) bool { return s.Dirty })

	r.ed.RequestClose()
	if !revh13WaitModal(t, r, true) {
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatal("premise: close modal never opened")
	}

	// Answer the real close modal with Enter (Save all).
	r.sf.key(port.KeyEnter, 0)
	select {
	case <-inReplace:
	case <-time.After(5 * time.Second):
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatal("premise: modal Save all never entered Store.Replace")
	}

	// Concurrent DiscardAll while Save all's Store.Replace is about to fail.
	discardDone := make(chan struct{})
	go func() {
		defer close(discardDone)
		_, _ = r.ed.DiscardAll(context.Background())
	}()
	// Wait deterministically until DiscardAll has called doc.Discard().
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var discarded bool
		revh13OnWS(r, func(ws *ui.Workspace) {
			discarded = ws.DocumentOf("a.go").CloseState().Kept == view.KeptDiscarded
		})
		if discarded {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	relOnce.Do(func() { close(releaseReplace) })

	var got CloseOutcome
	select {
	case got = <-outcomes:
	case <-time.After(5 * time.Second):
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatal("timed out waiting for OnCloseOutcome")
	}
	<-discardDone
	r.ed.CloseDiscard()
	<-r.ed.Done()

	disk, _, err := base.Read(context.Background(), "/mem/ws/a.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(disk), "// unsaved edit\n") {
		t.Fatalf("premise: failed save unexpectedly wrote to disk: %q", string(disk))
	}
	if got.Kind == ClosedSaved {
		t.Fatalf("RequestClose reported ClosedSaved (%+v) after Save all failed with disk full and on-disk bytes do not contain the edit", got)
	}
}
