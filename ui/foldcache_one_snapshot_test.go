package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// The folded-items cache stamps each tab with what it decided on, so a
// tab's text that moves after the decision (changedFoldedDecided: a disk
// change merged into a clean tab) is not recorded as hashed. These are the
// deterministic forms of zz_foldcache_false_tick_test.go, one run each, for
// the bulk ticks that read changedFolded: a section's box (tickSection) and
// a file's mark-many (markMany).

type fcOneSnap struct {
	t        *testing.T
	l        *Loop
	s        *surface
	w        *Workspace
	at       *tab
	aPath    string
	loadText string
	changed  string
	items    []*reviewdoc.Item
}

func newFCOneSnap(t *testing.T) *fcOneSnap {
	l, s := fcSurface(t, 6)
	t.Cleanup(func() { l.Close() })
	w := l.W
	fcTabsCaughtUp(t, l, s, 6)
	s.until("a/a.go's excerpt live", func() bool { return w.CodeGoTo(s.h, "return 222") == nil })
	s.frame()
	w.Run(s.h, CmdFoldFile)
	s.frame()
	if !w.fileFoldedNow("a/a.go") {
		t.Fatal("premise: a/a.go not folded")
	}
	at := w.tabs["a/a.go"]
	if at == nil || at.doc == nil || at.doc.Modified() {
		t.Fatal("premise: a/a.go has no clean tab")
	}
	if len(w.changedFolded()) != 0 {
		t.Fatalf("premise: a clean folded file counts changed: %v", w.changedFolded())
	}
	f := &fcOneSnap{t: t, l: l, s: s, w: w, at: at, aPath: filepath.Join(w.cfg.Root, "a", "a.go")}
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "a/a.go" {
			if it.State == reviewdoc.Reviewed {
				t.Fatal("premise: an a/a.go item is already ticked")
			}
			f.items = append(f.items, it)
		}
	}
	if len(f.items) == 0 {
		t.Fatal("premise: no a/a.go items")
	}
	f.loadText = at.doc.Buf.Snapshot().Text().String()
	disk, err := os.ReadFile(f.aPath)
	if err != nil || !bytes.Equal(disk, []byte(f.loadText)) {
		t.Fatalf("premise: a/a.go's tab is not the disk's text (%v)", err)
	}
	f.changed = strings.Replace(f.loadText, "return 222", "return 333", 1)
	return f
}

// mergeTo writes text to a/a.go and waits, with no frame, until the clean
// tab took it in through the document's merge.
func (f *fcOneSnap) mergeTo(text string) {
	t := f.t
	t.Helper()
	if err := os.WriteFile(f.aPath, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; {
		// sure: the merge's flight ended (its text lands in the buffer
		// before it ends, and until then the tab counts changed)
		if _, _, mod, _, sure := f.at.doc.StampSure(); sure && !mod && f.at.doc.Buf.Snapshot().Text().String() == text {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("a/a.go's tab never took in the write (modified %v)", f.at.doc.Modified())
		}
		f.at.doc.CheckDisk()
		f.at.doc.MergeDisk(view.Agent)
		time.Sleep(5 * time.Millisecond) // waiting for a condition, not ordering
	}
}

// computeWithMerge runs a fresh changedFolded whose tabs are decided on
// the text before text is merged in, the merge landing before the cache is
// stored.
func (f *fcOneSnap) computeWithMerge(text string) {
	f.t.Helper()
	ran := 0
	changedFoldedDecided = func() {
		if ran++; ran == 1 {
			f.mergeTo(text)
		}
	}
	defer func() { changedFoldedDecided = nil }()
	f.w.rv.code.changed.snap = nil // a fresh computation
	f.w.changedFolded()
	if ran != 1 {
		f.t.Fatalf("premise: the seam ran %d times", ran)
	}
}

// changedAll fails unless every a/a.go item counts changed.
func (f *fcOneSnap) changedAll(when string) {
	f.t.Helper()
	got := f.w.changedFolded()
	for _, it := range f.items {
		if !got[it.Content] {
			f.t.Errorf("%s: a/a.go's text is not the load's but %v counts unchanged", when, it.Content)
		}
	}
}

func (f *fcOneSnap) ticked() int {
	n := 0
	for _, it := range f.w.rv.shown.Items {
		if it.Header.Title == "a/a.go" && it.State == reviewdoc.Reviewed {
			n++
		}
	}
	return n
}

func TestFoldCacheMarkManyNoFalseTickAfterMerge(t *testing.T) {
	f := newFCOneSnap(t)
	f.computeWithMerge(f.changed)
	f.changedAll("after a merge between the decision and the store")
	f.w.markMany(f.items, "a/a.go")
	if n := f.ticked(); n > 0 {
		t.Fatalf("FALSE TICK: markMany ticked %d a/a.go items whose text changed on disk (%q)", n, f.w.Message())
	}
}

func TestFoldCacheSectionBoxNoFalseTickAfterMerge(t *testing.T) {
	f := newFCOneSnap(t)
	sec := f.items[0].Section()
	id, _ := hsSectionRow(t, f.w, sec)
	f.computeWithMerge(f.changed)
	f.changedAll("after a merge between the decision and the store")
	f.w.tickSection(id, sec)
	if len(f.w.rv.code.ticks) != 0 {
		t.Fatal("premise: the section's tick did not finish in the press")
	}
	if n := f.ticked(); n > 0 {
		t.Fatalf("FALSE TICK: the section's box ticked %d a/a.go items whose text changed on disk (%q)", n, f.w.Message())
	}
}

// Two merges in a row, both after the decision: back to the load's text,
// the items are unchanged again and tick; the cache answers from the store
// when nothing moved (it stays useful).
func TestFoldCacheTwoMergesThenUnchangedAndCached(t *testing.T) {
	f := newFCOneSnap(t)
	f.computeWithMerge(f.changed)
	f.changedAll("first merge")
	f.computeWithMerge(f.loadText)
	if got := f.w.changedFolded(); len(got) != 0 {
		t.Fatalf("a/a.go back at the load's text counts changed: %v", got)
	}
	computed := 0
	changedFoldedDecided = func() { computed++ }
	defer func() { changedFoldedDecided = nil }()
	f.w.changedFolded()
	f.w.changedFolded()
	if computed != 0 {
		t.Fatalf("the cache computed %d times with nothing changed", computed)
	}
	f.mergeTo(f.changed)
	f.changedAll("a merge with no seam")
	if computed != 1 {
		t.Fatalf("premise: a merge recomputed %d times", computed)
	}
	f.w.changedFolded()
	if computed != 1 {
		t.Fatalf("the cache computed again with nothing changed since (%d)", computed)
	}
	changedFoldedDecided = nil
	f.mergeTo(f.loadText)
	if got := f.w.changedFolded(); len(got) != 0 {
		t.Fatalf("a/a.go back at the load's text counts changed: %v", got)
	}
	f.w.markMany(f.items, "a/a.go")
	if n := f.ticked(); n != len(f.items) {
		t.Fatalf("markMany ticked %d of %d unchanged a/a.go items (%q)", n, len(f.items), f.w.Message())
	}
}
