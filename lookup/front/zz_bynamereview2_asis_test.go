package front

// Review 2 of t3/def-byname-loading (46b16cef8): the as-is check's word
// decides whether a definition click answers "by name · gopls loading".

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// SMALL: StatusLoading clears only when a question in the folder is
// answered. A load longer than the warm's budget (30 s; the 5.7 GB repo)
// times every warm out, so once gopls has loaded, the as-is check still
// says "gopls loading" and the next click is answered by name again
// (no confirm, a shadowed name jumps wrong) though gopls would answer at
// once.
func TestZZByNameReview2LoadedAfterATimedOutQuestionIsNotLoading(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	snap := snapOf(t, filepath.Join(root, "a.go"))
	fk.set("hold", "") // gopls loading: no answer yet
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	_, err := h.Definition(ctx, atCall(root), snap) // the warm, cut by its budget
	cancel()
	if err == nil {
		t.Fatal("the question was answered while gopls held its answers")
	}
	waitStatus(t, h, StatusLoading)
	fk.unset("hold") // the load is over: gopls answers at once now
	time.Sleep(100 * time.Millisecond)
	actx, acancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer acancel()
	if _, err := h.DefinitionAsIs(actx, atCall(root), snap); notAsIs(err, "gopls loading") {
		t.Fatalf("gopls loaded and answering, the as-is check says %v: the click is answered by name", err)
	}
}

// SMALL: after a start that crashed (within failBackoff), the as-is check
// says "gopls not running", so the click is answered "by name · gopls
// loading" and its warm meets "crashed": a gopls that cannot start (bad go
// env, a gopls that dies on this repo) reads as loading at every click,
// where the walk-first click said it crashed. (The word predates this
// branch and this test fails on its parent too; what is new is that
// LookupFast turns "gopls not running" into an answer by name.)
func TestZZByNameReview2CrashedIsNotLoading(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	snap := snapOf(t, filepath.Join(root, "a.go"))
	fk.set("failinit", "")
	if _, err := h.Definition(context.Background(), atCall(root), snap); err == nil {
		t.Fatal("a gopls that exits at initialize answered")
	}
	_, err := h.DefinitionAsIs(context.Background(), atCall(root), snap)
	if notAsIs(err, "gopls not running") || notAsIs(err, "gopls loading") {
		t.Fatalf("gopls crashed at start; the as-is check says %v (the strip: by name · gopls loading)", err)
	}
}
