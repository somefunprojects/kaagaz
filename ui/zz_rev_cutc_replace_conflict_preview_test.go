package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL (Replace across files preview accuracy under R39 DiskConflict):
// replaceFilesPreview snapshots openTabs (including conflict: t.doc.DiskConflict())
// before the async search runs, and replaceFilesPreviewLanded computes counts
// and previewReady from that stale snapshot instead of re-checking live
// w.tabs[p].doc.DiskConflict() when the preview lands on the UI goroutine.
// If an open tab becomes conflicted while preview is in flight, the landed
// preview still reports it as replaceable (and arms previewReady) instead of
// reporting "1 conflicted" / "no replaceable matches".
func TestZZRevCutCReplaceFilesPreviewReflectsConflictArrivingDuringSearch(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go": searchA,
		"b.go": "nothing matching here\n",
	})
	doc := w.cur.doc
	w.FileEditor().ReplaceText(0, 0, "// mine\n")
	s.frame()

	gate := make(chan struct{})
	f.gate["alpha"] = gate
	f.res["alpha"] = hits(false, false, "a.go:2")

	s.replFiles()
	s.typ("alpha")
	s.press(port.KeyTab, 0)
	s.typ("ALPHA")
	s.press(port.KeyEnter, 0) // starts async preview while a.go is not yet conflicted
	s.frame()
	if w.inp == nil || w.inp.search == nil || !w.inp.search.previewing {
		t.Fatalf("setup: expected previewing=true, got %q", boxSays(w))
	}

	// While the preview search is in flight, a.go is deleted on disk -> DiskConflict.
	if err := os.Remove(doc.Path); err != nil {
		t.Fatal(err)
	}
	doc.CheckDisk()
	s.until("disk conflict", doc.DiskConflict)

	// Unblock the async preview search and let replaceFilesPreviewLanded run.
	close(gate)
	s.settle()

	got := boxSays(w)
	if !strings.Contains(got, "no replaceable matches") || !strings.Contains(got, "1 conflicted") {
		t.Fatalf("preview landed after DiskConflict = %q, want 'no replaceable matches' and '1 conflicted'", got)
	}
	if w.inp.search.previewReady {
		t.Fatalf("previewReady = true despite only matching tab a.go being in DiskConflict (say=%q)", got)
	}
}
