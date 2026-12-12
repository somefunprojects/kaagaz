package ui

import (
	"crypto/sha256"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG (regression from ui/buffers.go:194-196 placing w.isLib before w.ids.Lookup):
// index/lookup/finish.go:108-110 emits External:true, Lib:... for a gitignored
// GOROOT/GOMODCACHE path inside the workspace root (e.g. .toolchains/go/...),
// and w.addLib (ui/libfiles.go:43-54) accepts it without checking whether it is
// inside w.cfg.Root. When that file is already open as an editable workspace tab
// (even with unsaved edits) under its workspace name rel, opening a references
// list on abs now short-circuits w.isLib(abs) in (*wsBuffers).Name before
// w.ids.Lookup(abs), opening a SECOND read-only tab w.tabs[abs] from disk and
// hiding the open editable buffer. (On editor, wsBuffers.Name hit w.ids.Lookup
// and reused w.tabs[rel].)
func TestZZLibLoopReviewInsideWorkspaceAlreadyOpenSplitsTab(t *testing.T) {
	libBody, line1, line2 := makeTwoHitGoFile("fmt")
	rel := ".toolchains/go/src/fmt/print.go"
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go":       defSrc,
		".gitignore": ".toolchains/\n",
		rel:          libBody,
	})
	abs := filepath.Join(root, filepath.FromSlash(rel))

	// Open the workspace file as a normal editable tab and make an unsaved edit.
	if err := w.Open(s.h, rel, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs[rel] == nil || w.cur.path != rel {
		t.Fatalf("premise: %q not open (cur=%q)", rel, w.cur.path)
	}
	origDoc := w.tabs[rel].doc
	if origDoc.ReadOnlyReason() != "" {
		t.Fatalf("premise: workspace tab %q is read-only (%q)", rel, origDoc.ReadOnlyReason())
	}
	w.cur.ed.Exec(paneHost{s.h}, "edit.insert", view.Args{Text: "// UNSAVED_EDIT\n"})
	s.frame()
	if !origDoc.Modified() {
		t.Fatal("premise: edit did not mark workspace tab modified")
	}

	// Switch back to a.go and trigger Find References returning the gitignored
	// toolchain file as External+Lib (as index/lookup/finish.go:108 emits).
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()

	libHash := sha256.Sum256([]byte(libBody))
	hits := []wire.LookupHit{
		{Path: abs, Line: line1, Col: 2, External: true, Lib: "fmt · go1.99.0", Disk: libHash},
		{Path: abs, Line: line2, Col: 2, External: true, Lib: "fmt · go1.99.0", Disk: libHash},
	}
	assertRefsTwoExcerptsSettle(t, w, s, abs, abs, line1, line2, hits)

	if w.tabs[abs] != nil && w.tabs[rel] != nil {
		t.Fatalf("same file split into two tabs: w.tabs[%q] (doc=%p modified=%v ro=%q) AND w.tabs[%q] (doc=%p modified=%v ro=%q)",
			rel, origDoc, origDoc.Modified(), origDoc.ReadOnlyReason(),
			abs, w.tabs[abs].doc, w.tabs[abs].doc.Modified(), w.tabs[abs].doc.ReadOnlyReason())
	}
	mb := w.listResults()
	snap := mb.m.Snapshot()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc != nil {
			if !strings.Contains(it.Text.Doc.Buf.Snapshot().Text().String(), "UNSAVED_EDIT") {
				t.Fatalf("multibuffer excerpt shows disk copy instead of already-open editable document")
			}
		}
	}
}

// BIG (pre-existing on editor; breaks Q1/Q5 for a path addLib accepted and the
// workspace later added): once w.addLib records an absolute path inside
// w.cfg.Root (as index/lookup/finish.go:108 produces for a gitignored toolchain
// dir), w.libs keeps it for the workspace's life. If the workspace later tracks
// or opens that file by its relative path rel in any multibuffer,
// wsBuffers.Name(rel) returns rel (w.isLib(rel) is false), wsBuffers.Acquire(rel)
// calls w.fetch(rel, true), and readFile -> resolveWithin(rel) calls
// w.relDisk(w.storePath(rel)) == w.relDisk(abs) -> abs (w.isLib(abs) is true),
// installing w.tabs[abs] instead of w.tabs[rel]. Every rebuild then misses
// w.tabs[rel] and re-fetches forever while w.tabs[abs] leaks unheld.
func TestZZLibLoopReviewAddedToWorkspaceLoopsAcquire(t *testing.T) {
	libBody, _, _ := makeTwoHitGoFile("fmt")
	rel := ".toolchains/go/src/fmt/print.go"
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go": defSrc,
		rel:    libBody,
	})
	abs := filepath.Join(root, filepath.FromSlash(rel))

	if !w.addLib(abs, "fmt · go1.99.0") {
		t.Fatal("premise: addLib refused")
	}

	if err := w.OpenMultibuffer(s.h, []string{
		rel + ":4-4",
		rel + ":35-35",
	}); err != nil {
		t.Fatalf("OpenMultibuffer(%q) failed: %v", rel, err)
	}

	settled := false
	for i := 0; i < 60; i++ {
		s.frame()
		mb := w.listResults()
		if mb != nil {
			states := mb.m.States()
			if len(states) == 2 && states[0] == mbuf.Live && states[1] == mbuf.Live && !w.Busy() && !w.Queued() {
				settled = true
				break
			}
		}
		if w.Busy() && !w.Queued() {
			time.Sleep(2 * time.Millisecond)
		}
	}
	if !settled {
		mb := w.listResults()
		w.mu.Lock()
		checks, flights := w.checks, len(w.flights)
		w.mu.Unlock()
		t.Fatalf("workspace-relative multibuffer looped forever after addLib(%q): checks=%d flights=%d busy=%v states=%v tabs[%q]=%v tabs[%q]=%v",
			abs, checks, flights, w.Busy(), mb.m.States(), rel, w.tabs[rel] != nil, abs, w.tabs[abs] != nil)
	}
}
