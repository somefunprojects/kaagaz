package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Reviewer round 8 (copies-rest, 6696e76a0): the tab guard for items that
// need it (copy parts, partly-live items, zero-text items) runs only while
// the tab is Modified() or the file is past MaxFiles. Within the cap, a save
// (or a disk write merged into a clean tab) that lands before the review
// reloads leaves a clean tab whose text is not the load's, and the item is
// no longer guarded: R115, no tick over changed code.

// cr8HoldNextReload holds the next tree read (the look a save starts, or a
// load) until the test ends, so no reload lands; it returns a channel that
// fires when the read is held. Saves here do not reload the review on their
// own: the strip says "changed since the review loaded: ctrl-alt-L reloads",
// so the window below lasts until the person reloads.
func cr8HoldNextReload(t *testing.T) chan struct{} {
	t.Helper()
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	var calls atomic.Int32
	was := testHookTreeRead
	testHookTreeRead = func() {
		if calls.Add(1) == 1 {
			entered <- struct{}{}
			<-release
		}
	}
	t.Cleanup(func() {
		testHookTreeRead = was
		select {
		case <-release:
		default:
			close(release)
		}
	})
	return entered
}

func cr8WaitHeld(s *surface, entered chan struct{}) {
	s.until("reload held", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})
	s.frame()
}

// cr8PartlyLive is one file within the cap whose single item is partly live:
// the "a := 10" part binds to the tab, the "b := 20 // ​hidden" part is
// a read-only copy (hidden character).
func cr8PartlyLive(t *testing.T) (*Loop, *surface, *reviewdoc.Item, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	oldSrc := "package p\n\nfunc Big() int {\n\ta := 1\n" +
		strings.Repeat("\t_ = 0\n", 20) +
		"\tb := 2\n\treturn a + b\n}\n"
	newSrc := "package p\n\nfunc Big() int {\n\ta := 10\n" +
		strings.Repeat("\t_ = 0\n", 20) +
		"\tb := 20 // ​hidden\n\treturn a + b\n}\n"
	if _, err := NewScratchWorkspace(root, map[string]string{"p.go": oldSrc}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "p.go"), []byte(newSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        "HEAD",
		StateDir:    filepath.Join(dir, "state"),
		Open:        "p.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.size = port.Point{X: 1100, Y: 400}
	s.settle()
	s.until("review loaded", func() bool { return l.W.CodeView() && len(l.W.ReviewItems()) >= 1 && !l.W.Busy() })
	s.frame()
	if len(l.W.rv.shown.Items) != 1 {
		t.Fatalf("premise: expected 1 item for Big(), got %d", len(l.W.rv.shown.Items))
	}
	it := l.W.rv.shown.Items[0]
	snap := l.W.ReviewComposite()
	if !snap.HasCopy(it.Content) || !snap.NeedsTabGuard(it.Content) || snap.IsPastCap(it.Content) {
		t.Fatalf("premise: want a within-cap partly-live item with a copy part (HasCopy=%v NeedsTabGuard=%v IsPastCap=%v)",
			snap.HasCopy(it.Content), snap.NeedsTabGuard(it.Content), snap.IsPastCap(it.Content))
	}
	return l, s, it, root
}

func cr8TypeInCopyPart(t *testing.T, l *Loop, s *surface, text string) {
	t.Helper()
	l.W.setFocus(s.h, paneLeft)
	if err := s.driver().GoTo("b := 20"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type(text)
	s.frame()
	if !l.W.cur.doc.Modified() {
		t.Fatal("premise: tab not modified")
	}
}

func cr8Mark(t *testing.T, l *Loop, c reviewdoc.ContentID) view.MarkState {
	t.Helper()
	return crHeadMark(crItemHead(t, l.W, c))
}

// An edit to the copy part's line, saved before the review reloads: the
// tab is clean but not the load. A tick then ticks the item over code the
// reviewer never saw (the copy part still shows the load's line).
func TestZZCR8PartlyLiveCopyPartSavedBeforeReloadTicks(t *testing.T) {
	l, s, it, _ := cr8PartlyLive(t)
	cr8TypeInCopyPart(t, l, s, "/*saved*/ ")

	entered := cr8HoldNextReload(t)
	l.W.Document().Save(false)
	l.W.Document().WaitSave()
	cr8WaitHeld(s, entered)
	if l.W.cur.doc.Modified() {
		t.Fatal("premise: tab still modified after save")
	}

	l.W.markItem(it)
	s.frame()
	if cur, _ := l.W.rv.shown.Item(it.Content); cur.State == reviewdoc.Reviewed {
		t.Errorf("markItem ticked a partly-live item whose copy-part line was edited and saved before the reload (changedFolded=%v, msg=%q)",
			l.W.changedFolded()[it.Content], l.W.Message())
	}
}

// Same, through the file's box (bulk path: tickPlan).
func TestZZCR8PartlyLiveCopyPartSavedBeforeReloadFileTick(t *testing.T) {
	l, s, it, _ := cr8PartlyLive(t)
	cr8TypeInCopyPart(t, l, s, "/*saved*/ ")

	entered := cr8HoldNextReload(t)
	l.W.Document().Save(false)
	l.W.Document().WaitSave()
	cr8WaitHeld(s, entered)

	l.W.markMany([]*reviewdoc.Item{it}, "file")
	s.frame()
	if cur, _ := l.W.rv.shown.Item(it.Content); cur.State == reviewdoc.Reviewed {
		t.Errorf("file/bulk tick ticked a partly-live item whose copy-part line was edited and saved before the reload (msg=%q)", l.W.Message())
	}
}

// A ticked partly-live item: an unsaved edit to its copy part shows it
// changed (not done); saving, with the reload still to come, draws it done
// again over the changed code.
func TestZZCR8TickedPartlyLiveShowsDoneAgainAfterSave(t *testing.T) {
	l, s, it, _ := cr8PartlyLive(t)
	l.W.markItem(it)
	s.frame()
	if cur, _ := l.W.rv.shown.Item(it.Content); cur.State != reviewdoc.Reviewed {
		t.Fatalf("premise: clean tick failed (msg=%q)", l.W.Message())
	}
	cr8TypeInCopyPart(t, l, s, "/*edited*/ ")
	if m := cr8Mark(t, l, it.Content); m == view.MarkDone {
		t.Errorf("unsaved: ticked partly-live item still drawn done over an unsaved edit to its copy part")
	}

	entered := cr8HoldNextReload(t)
	l.W.Document().Save(false)
	l.W.Document().WaitSave()
	cr8WaitHeld(s, entered)
	if m := cr8Mark(t, l, it.Content); m == view.MarkDone {
		t.Errorf("saved, reload held: ticked partly-live item drawn done again over the saved edit to its copy part")
	}
}

// An agent writes the copy part's line to disk; the clean tab takes it in
// before the review reloads. The tab never was Modified(), so the ticked
// item stays done, and an unticked one can be ticked, over code the review
// does not show.
func TestZZCR8AgentWriteMergedIntoCleanTabTicksCopyPart(t *testing.T) {
	l, s, it, root := cr8PartlyLive(t)
	_ = cr8HoldNextReload(t)
	cur := l.W.cur.doc.Buf.Snapshot().Text().String()
	agent := strings.Replace(cur, "b := 20 //", "b := 2000 //", 1)
	if agent == cur {
		t.Fatal("premise: copy-part line not found in tab")
	}
	if err := os.WriteFile(filepath.Join(root, "p.go"), []byte(agent), 0o644); err != nil {
		t.Fatal(err)
	}
	l.W.CheckDisk("p.go")
	s.until("tab took in the agent write", func() bool {
		tb := l.W.tabs["p.go"]
		return tb != nil && !tb.doc.Modified() && strings.Contains(tb.doc.Buf.Snapshot().Text().String(), "b := 2000")
	})
	s.frame()

	l.W.markItem(it)
	s.frame()
	if c, _ := l.W.rv.shown.Item(it.Content); c.State == reviewdoc.Reviewed {
		t.Errorf("markItem ticked a partly-live item whose copy-part line an agent changed on disk (taken in by the clean tab) before the reload (msg=%q)", l.W.Message())
	}
}

// An added file's zero-text "file added" item: typed into and saved before
// the reload. The tick is not refused.
func TestZZCR8ZeroTextSavedBeforeReloadTicks(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{"open.txt": "open\n"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "empty.go"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        "HEAD",
		StateDir:    filepath.Join(dir, "state"),
		Open:        "open.txt",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 400}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.rv.shown.Items) >= 1
	})
	for range 3 {
		s.frame()
	}
	var zeroIt *reviewdoc.Item
	snap := w.ReviewComposite()
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "empty.go" && len(snap.Texts(it.Content)) == 0 {
			zeroIt = it
			break
		}
	}
	if zeroIt == nil {
		t.Fatal("premise: expected a zero-text item for empty.go")
	}
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "empty.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("empty.go open", func() bool { return w.cur != nil && w.cur.path == "empty.go" })
	s.driver().Type("package p // saved before reload\n")
	s.frame()

	entered := cr8HoldNextReload(t)
	w.Document().Save(false)
	w.Document().WaitSave()
	cr8WaitHeld(s, entered)
	if w.tabs["empty.go"].doc.Modified() {
		t.Fatal("premise: tab still modified after save")
	}

	w.markItem(zeroIt)
	s.frame()
	if cur, _ := w.rv.shown.Item(zeroIt.Content); cur.State == reviewdoc.Reviewed {
		t.Errorf("markItem ticked the zero-text item of empty.go after its text was typed and saved before the reload (zeroTextTabChanged=%v, msg=%q)",
			w.zeroTextTabChanged(zeroIt), w.Message())
	}
}
