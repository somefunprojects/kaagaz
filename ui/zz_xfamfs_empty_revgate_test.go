package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// When a live shown file in the review is emptied (or starts empty/truncated),
// reviewPart returns ok=true with p.a == p.b == 0. reviewParts drops it from
// f.parts (`else if p.b > p.a`) without adding it to missed, so the revision
// gate (`for _, p := range f.parts`) stops watching that document's revision.
// A subsequent edit, undo, or external merge that puts matching text into that
// live file never triggers a recount: the review paints the match live while
// find reports a stale low count and 0 files not searched (silent miss).
func TestZZXfamFSEmptyLiveExcerptDroppedFromRevGate(t *testing.T) {
	w, s := rfSurface(t)
	rfFind(w, s, "needle")
	if got := w.FindCount(); !strings.HasPrefix(got, "1 of 3") {
		t.Fatalf("premise: count %q, want 1 of 3", got)
	}

	// Find b/b.go's live document from the current find parts.
	var bDoc *view.Document
	for _, p := range w.inp.find.parts {
		if p.ti != nil && p.ti.Path == "b/b.go" {
			bDoc = p.doc
			break
		}
	}
	if bDoc == nil {
		t.Fatal("premise: b/b.go not in find parts")
	}

	// Step 1: empty b/b.go's buffer (deletes all bytes -> p.a == p.b == 0).
	snap := bDoc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: snap.Text().Len(), Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bDoc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s.frame()
	if got := w.FindCount(); !strings.HasPrefix(got, "1 of 2") || strings.Contains(got, "file not searched") || strings.Contains(got, "files not searched") {
		t.Fatalf("premise after emptying b/b.go: count %q, want 1 of 2 with 0 unsearched", got)
	}

	// Step 2: restore matching text in b/b.go (e.g. undo, edit, or merge).
	snap = bDoc.Buf.Snapshot()
	cs, err = change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: rfB1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bDoc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s.frame()
	}

	// b/b.go is painted live and wholly shown with "needle" again; the count
	// must recount to 3 matches (or never silently stay at 2 with 0 unsearched).
	if got := w.FindCount(); !strings.Contains(got, " of 3") {
		t.Fatalf("stale result after editing previously-empty live file b/b.go: FindCount() = %q, want 3 matches", got)
	}
}

// Same revision-gate miss on a file that starts truncated (0 bytes in the
// working tree vs non-empty at HEAD): find drops it from f.parts on open
// because p.a == p.b == 0, then an external merge bringing text into the file
// never triggers a recount and the new match is silently missed.
func TestZZXfamFSTruncatedFileMergeMissedByRevGate(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	files["a/a.go"] = rfA0
	files["e/e.go"] = "package e\n\nfunc E() int { return 1 }\n"
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
		l.Close()
	})
	s := newSurface(t, l.W)
	s.settle()

	// Modify a/a.go and truncate e/e.go to 0 bytes.
	fcWrite(t, root, "a/a.go", rfA1)
	if err := os.WriteFile(filepath.Join(root, "e/e.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	l.W.Run(s.h, CmdReviewReload)
	s.until("review with truncated e/e.go", func() bool {
		return !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil &&
			len(ffItemsOf(l.W, "a/a.go")) >= 1 && len(ffItemsOf(l.W, "e/e.go")) >= 1
	})
	l.W.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}

	// Verify premise: e/e.go is bound live with a 0-byte buffer.
	var eDoc *view.Document
	snap := l.W.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Path == "e/e.go" && it.Text.Doc != nil {
			eDoc = it.Text.Doc
			break
		}
	}
	if eDoc == nil || eDoc.Buf.Snapshot().Text().Len() != 0 {
		t.Fatalf("premise: expected live 0-byte e/e.go excerpt, doc=%v", eDoc != nil)
	}

	rfFind(l.W, s, "merged_trunc_needle")
	if got := l.W.FindCount(); got != "no matches"+rfRemoved {
		t.Fatalf("premise: count %q, want %q", got, "no matches"+rfRemoved)
	}

	// External disk edit merged into e/e.go's live buffer while find stays open.
	merged := "package e\n\nfunc E() int { return 9 // merged_trunc_needle }\n"
	if err := os.WriteFile(filepath.Join(root, "e/e.go"), []byte(merged), 0o644); err != nil {
		t.Fatal(err)
	}
	eDoc.CheckDisk()
	s.until("external merge applied to e/e.go", func() bool {
		s.frame()
		return strings.Contains(eDoc.Buf.Snapshot().Text().String(), "merged_trunc_needle")
	})
	for range 3 {
		s.frame()
	}

	// Wait: do NOT reload the review; the live excerpt already paints the merged
	// text on screen. Find must recount and find it.
	if got := l.W.FindCount(); !strings.HasPrefix(got, "1 of 1") {
		t.Fatalf("external merge into truncated live file e/e.go silently missed: FindCount() = %q, want 1 of 1", got)
	}
}
