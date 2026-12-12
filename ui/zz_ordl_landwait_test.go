package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Open question 1: landPending (foldfile.go:171) now waits while any read
// of the review's buffers is in flight (cv.bufs.waiting), not only the
// landing's own file. A landing outside the Order list (the call order's
// landItem, which a step or cmd-click into a folded file uses) is then held
// by the read of another file: a slow or stalled read (a big file, a stuck
// network or FUSE mount) holds every landing until it ends, and a read that
// never ends holds it for good, with nothing on screen saying why. On
// 03bd3a20d this lands at the next frame.
func TestZZOrdlLandNotHeldByAnotherFilesRead(t *testing.T) {
	r := newOrderRig(t)
	ffFold(t, r.w, r.s, "notes.txt", true)
	var c reviewdoc.ContentID
	for _, it := range r.w.rv.shown.Items {
		if it.Header.Title == "notes.txt" {
			c = it.Content
			break
		}
	}
	if c == (reviewdoc.ContentID{}) {
		t.Fatal("premise: no item of notes.txt")
	}
	// a read of a file the landing does not touch, still in flight
	r.w.rv.code.bufs.waiting["stalled.txt"] = true
	if !r.w.landItem(r.s.h, c) {
		t.Fatal("landItem refused an item of a folded file")
	}
	for range 30 {
		r.s.frame()
	}
	if r.w.rv.code.landAfter != nil {
		t.Fatalf("the landing in notes.txt is still pending after 30 frames, held by another file's read (folded %v, building %v)",
			r.w.fileFoldedNow("notes.txt"), r.w.codeBuilding())
	}
}
