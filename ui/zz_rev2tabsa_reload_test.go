package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Second reviewer of tabs-a (job A), R84 per view. The front's ruling: the
// person's own edits count as seen in every view; "only edits not the
// person's (agent, disk reload/merge) make a view's lines changed since
// painted and refuse". Document.Reload (file.reload, "load what is on
// disk") is recorded as an entry of the Human actor (view/document.go, so
// one undo takes it back), and seenLines takes every Human entry for an
// own edit: the reload's whole-file replace makes "own" true and the lines
// of the whole old file the range, of which one painted line is enough.
// Text from disk that no frame of the view painted is then commented on
// with no "press again".

// newSearchRoot is newSearchIn that also gives the workspace's root.
func newSearchRoot(t *testing.T, files map[string]string) (*Workspace, *surface, *fakeSearch, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.c.keep = true
	s.settle()
	f := &fakeSearch{res: map[string]wire.LookupResult{}, gate: map[string]chan struct{}{}}
	NewControl(l.W, wire.NewHub(nil)).SetSearch(f.search)
	return l.W, s, f, root
}

// reloadUnpainted: caret on "alpha beta" in view (the results, or the file
// tab), a frame; the file changes on disk and the person's file.reload
// brings it in; cmd-K in that view before it repaints.
func reloadUnpainted(t *testing.T, inResults bool) {
	tail := strings.Repeat("filler line\n", 400) // more than any view paints: the old code asked every line of the old file painted
	w, s, f, root := newSearchRoot(t, map[string]string{"a.go": searchA + tail, "b.go": "beta one\nbeta two\n"})
	d := w.tabs["a.go"].doc
	if inResults {
		f.res["beta"] = hits(false, false, "a.go:1", "a.go:2", "b.go:1")
		s.searchFor("beta")
		if err := w.MultibufferGoTo(s.h, "alpha"); err != nil {
			t.Fatal(err)
		}
	} else {
		w.cur.ed.SelectRange(s.h, 3, 3)
	}
	s.frame()
	before := d.Buf.Snapshot().Rev()
	disk := "alpha EVIL\ngamma beta\nbeta delta\n" + tail
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(disk), 0o644); err != nil {
		t.Fatal(err)
	}
	if !d.Reload() {
		t.Fatal("the reload did not start")
	}
	d.WaitSave()
	snap := d.Buf.Snapshot()
	if snap.Text().String() != disk {
		t.Fatalf("not reloaded: %.40q (%q)", snap.Text().String(), w.Message())
	}
	for en := range snap.Entries(before) {
		if en.Actor != view.Human {
			t.Skipf("the disk change came in by a merge of actor %d first; this test is about the reload", en.Actor)
		}
	}
	s.key("cmd-K")
	if w.comp != nil && strings.Contains(w.comp.sel.Quote, "EVIL") {
		t.Fatalf("BIG: cmd-K in the %s right after file.reload opened a box on %q, text from disk no frame of this view painted (it painted \"alpha beta\"); the ruling counts a disk reload as not the person's: \"press again\"", map[bool]string{true: "results", false: "file tab"}[inResults], w.comp.sel.Quote)
	}
}

// BIG: in the results tab.
func TestRev2TabsAReloadIsNotOwnEditInResults(t *testing.T) { reloadUnpainted(t, true) }

// BIG: the same in the file tab itself (one view: the reload is no more
// seen there).
func TestRev2TabsAReloadIsNotOwnEditInFileTab(t *testing.T) { reloadUnpainted(t, false) }
