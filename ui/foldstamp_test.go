package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// showAgain shows the review again (LayoutSplit) and waits until the
// shown load is built and painted.
func showAgain(s *surface, w *Workspace) {
	w.cfg.Layout = LayoutSplit
	s.until("review rebuilt", func() bool {
		return w.reviewShown() && !w.codeBuilding() && w.rv.code.doc == w.rv.shown && w.ReviewComposite().Doc == w.rv.shown
	})
	s.frame()
}

// ticked reports whether item c of the shown review is ticked.
func ticked(w *Workspace, c reviewdoc.ContentID) bool {
	it, ok := w.rv.shown.Item(c)
	return ok && it.State == reviewdoc.Reviewed
}

// unfoldHidden opens a review of 66 changed files (past MaxFiles, so a
// fold is never patched in place), folds m00.go, hides the review, lets a
// frame drop cv.doc (remakeFile refused), and unfolds m00.go while hidden.
// With edit, m00.go holds an unsaved edit outside its hunk first.
func unfoldHidden(t *testing.T, edit bool) (*Loop, *surface, *reviewdoc.Item) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	var filler strings.Builder
	for i := range 25 {
		fmt.Fprintf(&filler, "// filler %02d\n", i)
	}
	files := map[string]string{"open.txt": "open\n", "m00.go": "package p\n\nfunc M00() int { return 1 }\n" + filler.String()}
	for i := 1; i < 66; i++ {
		files[fmt.Sprintf("m%02d.go", i)] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte("package p\n\nfunc M00() int { return 2 }\n"+filler.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 66; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("m%02d.go", i)), fmt.Appendf(nil, "package p\n\nfunc M%02d() int { return 2 }\n", i), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 66
	})
	if err := w.Open(s.h, filepath.Join(w.cfg.Root, "m00.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	ffFold(t, w, s, "m00.go", true)
	w.cfg.Layout = LayoutFile
	w.setFocus(s.h, paneLeft)
	s.frame()
	// an unsaved edit: the frame's foldNotes remakes m00.go's head, which
	// cannot patch past MaxFiles, and drops cv.doc
	mt := w.tabs["m00.go"]
	add := "\nfunc AddedUnsaved() int { return 77 }\n"
	snap := mt.doc.Buf.Snapshot()
	end := snap.Text().Len()
	cs, err := change.New(end, change.Replace{Start: end, End: end, Text: add})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mt.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s.frame()
	if !edit { // taken back out: the tab's text is the load's again
		snap := mt.doc.Buf.Snapshot()
		n := snap.Text().Len()
		cs, err := change.New(n, change.Replace{Start: end, End: n, Text: ""})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mt.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		s.frame()
	}
	if w.rv.code.doc != nil {
		t.Fatal("premise: cv.doc set while the review is hidden")
	}
	var it *reviewdoc.Item
	for _, x := range w.rv.shown.Items {
		if x.Header.Title == "m00.go" {
			it = x
		}
	}
	w.openFileOf(it.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded")
	}
	return l, s, it
}

// Unfolded while hidden, then the review tab closed and opened again:
// still not ticked over the unsaved edit.
func TestFoldStampHiddenThenTabReopenedTicksNothing(t *testing.T) {
	l, s, it := unfoldHidden(t, true)
	defer l.Close()
	w := l.W
	v := w.reviewTab()
	w.closeReview(s.h, w.whereIs(v), v)
	s.frame()
	if w.reviewTab() != nil {
		t.Fatal("premise: review tab still open")
	}
	w.toReview(s.h)
	showAgain(s, w)
	cur, _ := w.rv.shown.Item(it.Content)
	w.markItem(cur)
	s.frame()
	if ticked(w, it.Content) {
		t.Fatalf("ticked over unsaved edits after close and reopen (%q)", w.Message())
	}
}

// Unfolded while hidden with no unsaved edit: refused until a load begun
// after the unfold compares it, then it ticks (never refused for good).
func TestFoldStampHiddenCleanTicksAfterReload(t *testing.T) {
	l, s, _ := unfoldHidden(t, false)
	defer l.Close()
	w := l.W
	showAgain(s, w)
	if !w.rv.code.openedIn("m00.go", w.rv.shown.Ledger) {
		t.Fatal("the open while hidden was not stamped")
	}
	doc1 := w.rv.shown
	w.Run(s.h, CmdReviewReload)
	s.until("reloaded", func() bool {
		return w.rv.shown != doc1 && w.rv.shown.Ledger != doc1.Ledger && !w.Busy() && !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown
	})
	s.frame()
	if w.rv.code.openedIn("m00.go", w.rv.shown.Ledger) {
		t.Fatal("a load begun after the open still counts it unseen")
	}
	var cur *reviewdoc.Item
	for _, x := range w.rv.shown.Items {
		if x.Header.Title == "m00.go" {
			cur = x
		}
	}
	w.markItem(cur)
	s.frame()
	if !ticked(w, cur.Content) {
		t.Fatalf("a clean file opened while hidden never ticks after a reload (%q)", w.Message())
	}
}

// A save's refresh reuses the closed files of the last load
// (changeset.Refresh): it began, for the fold stamp, when that load
// began, so a file opened from a fold since is still unseen in it; the
// full load behind it, begun after the open, sees it.
func TestFoldStampSaveRefreshInheritsTheReusedLoadsStart(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base, err := NewScratchWorkspace(root, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "other.go"), []byte("package main\n\nvar X = 2\n"), 0o644)
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	s.until("the loads of the open", func() bool { return !w.rv.loading && !w.rv.again && !w.Busy() && !w.codeBuilding() })
	ffFold(t, w, s, "other.go", true)
	ffFold(t, w, s, "other.go", false)
	s.settle()
	if !w.rv.code.openedIn("other.go", w.rv.shown.Ledger) {
		t.Fatal("premise: the open from a fold not stamped against the shown load")
	}
	fasts := w.rv.fasts
	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"saved\") ")
	w.Document().Save(false)
	w.Document().WaitSave()
	unseen := false
	s.until("the save's refresh", func() bool {
		if w.rv.fasts > fasts { // the frame the refresh landed in
			unseen = w.rv.code.openedIn("other.go", w.rv.sess.Doc().Ledger)
			return true
		}
		return false
	})
	if !unseen {
		t.Fatal("the save's refresh, reusing a load begun before the open, counts the opened file seen")
	}
	s.until("the full load behind it", func() bool { return w.rv.againNext == false && !w.rv.loading && !w.Busy() && !w.codeBuilding() })
	s.settle()
	if w.rv.code.openedIn("other.go", w.rv.shown.Ledger) {
		t.Fatal("the full load begun after the open still counts the file unseen")
	}
}

// A watcher's disk check answers "dirty" just after a reload (doc3) lands
// mid sliced build, and the load nobody asked for (L3b) replaces doc3; the
// file is unfolded while L3b is in flight, with unsaved edits outside its
// hunk. Every load painted (doc2, doc3, L3b) began before the unfold:
// neither the item's tick nor its section's box ticks it, whichever is
// painted. (The disk check is held by hand, as the r9 premise wait found
// one answering late.)
func TestFoldStampUnaskedLoadMidBuildTicksNothing(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	filler := xfamr7Filler()
	files := map[string]string{"open.txt": "open\n", "m00.go": "package p\n\nfunc M00() int { return 1 }\n" + filler}
	for i := 1; i <= 8; i++ {
		files[fmt.Sprintf("m%02d.go", i)] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte("package p\n\nfunc M00() int { return 2 }\n"+filler), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 8; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("m%02d.go", i)), fmt.Appendf(nil, "package p\n\nfunc M%02d() int { return 2 }\n", i), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("doc1 loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 9
	})
	if err := w.Open(s.h, filepath.Join(w.cfg.Root, "m00.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.until("m00.go open and read", func() bool {
		tb := w.tabs["m00.go"]
		if tb == nil || tb.doc == nil {
			return false
		}
		_, _, _, _, sure := tb.doc.StampSure()
		return sure
	})
	ffFold(t, w, s, "m00.go", true)
	xfamr7AppendUnsaved(t, w, "m00.go", "\nfunc AddedUnsaved() int { return 77 }\n")
	s.frame()
	doc1 := w.rv.shown

	oldStep := codeStep
	codeStep = 1
	defer func() { codeStep = oldStep }()

	// doc2 builds in slices over the painted doc1
	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte("package p\n\nfunc M01() int { return 3 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.until("doc2 landed and building in slices", func() bool {
		return w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger && w.codeBuilding() && w.rv.code.doc == w.rv.shown && w.ReviewComposite().Doc == doc1
	})
	doc2 := w.rv.shown

	// doc3, with a disk check held that answers "dirty" just after doc3
	// lands; the load it starts (L3b) is held in turn
	w.mu.Lock()
	w.checks++
	w.mu.Unlock()
	answered := false
	defer func() {
		if !answered {
			w.mu.Lock()
			w.checks--
			w.mu.Unlock()
		}
	}()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	prevHook := testHookTreeRead
	defer func() { testHookTreeRead = prevHook }()
	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte("package p\n\nfunc M01() int { return 4 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	var doc3 *reviewdoc.Doc
	// while L3 is read, a frame only when one moves a load on: each steps
	// the sliced build, which must not end before L3 lands (under load a
	// starved loader let it)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited in vain for L3: %+v, %q", w.Summary(), w.Message())
		}
		w.mu.Lock()
		due := w.rvRes != nil || w.treeRes != nil || w.checks > 1
		w.mu.Unlock()
		if !w.rv.loading && w.rv.shown != nil && w.rv.shown.Ledger != doc2.Ledger {
			break
		}
		if due || !w.rv.loading && (w.rv.again || w.reviewDirty.Load()) {
			s.frame()
		}
	}
	s.until("doc3 landed mid build, the disk check answering", func() bool {
		w.mu.Lock()
		checks := w.checks
		w.mu.Unlock()
		if w.rv.loading || w.rv.shown == nil || w.rv.shown.Ledger == doc2.Ledger || w.rv.again || w.reviewDirty.Load() || checks != 1 {
			return false
		}
		doc3 = w.rv.shown
		testHookTreeRead = func() {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
		}
		w.reviewDirty.Store(true) // the held check answers: disk differs from the load it compared
		w.mu.Lock()
		w.checks--
		w.mu.Unlock()
		answered = true
		return true
	})
	if !w.codeBuilding() {
		t.Fatal("premise: doc3 landed after the sliced build ended")
	}
	s.until("L3b, asked by nobody, in flight", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})
	if w.rv.shown != doc3 {
		t.Fatal("premise: doc3 not shown while L3b is read")
	}

	// unfold m00.go while L3b is in flight and a build is under way
	it := xfamr7ItemOf(t, doc3, "m00.go")
	w.openFileOf(it.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded")
	}
	stamp := w.rv.code.opened["m00.go"]
	// L3b goes on; every load after it (a save's refresh, the full load
	// behind it) is held till the test ends, so the checks below run while
	// L3b is painted (under load they landed first)
	later := make(chan struct{})
	defer close(later)
	testHookTreeRead = func() { <-later }
	unblock()

	// whichever load is painted, while it began before the unfold: no tick
	// (a load begun after it compares the file; it may tick then, R115)
	unseenPainted := func() bool {
		d := w.ReviewComposite().Doc
		return d != nil && w.rv.code.startGen[d.Ledger] < stamp
	}
	tickNot := func(when string) {
		t.Helper()
		cur, ok := w.rv.shown.Item(it.Content)
		if !ok {
			t.Fatalf("premise: m00.go's item gone from the shown load (%s)", when)
		}
		w.markItem(cur)
		s.frame()
		if ticked(w, it.Content) {
			t.Fatalf("FALSE TICK (%s): markItem ticked m00.go over unsaved edits (painted load began at %d, unfold stamped %d, msg=%q)",
				when, w.rv.code.startGen[w.ReviewComposite().Doc.Ledger], stamp, w.Message())
		}
	}
	for i := 0; ; i++ {
		if i%15 == 0 && unseenPainted() {
			tickNot(fmt.Sprintf("frame %d", i))
		}
		if !w.codeBuilding() && w.rv.shown != doc3 && w.ReviewComposite().Doc == w.rv.shown {
			break // L3b painted, built whole
		}
		if i > 4000 {
			t.Fatal("premise: L3b never painted")
		}
		s.frame()
	}
	cur := w.ReviewComposite()
	if cur.Doc == doc1 || cur.Doc == doc2 || cur.Doc == doc3 || !unseenPainted() {
		t.Fatal("premise: the painted load is not L3b, begun before the unfold")
	}
	if _, folded := cur.FoldedHead(it.Content); folded {
		t.Fatal("premise: m00.go folded in the painted load")
	}
	tickNot("L3b painted")
	if !unseenPainted() {
		t.Fatal("premise: a load begun after the unfold came before the section's box")
	}
	// the section's box, pressed and its tick ended while L3b is painted
	id, _ := hsSectionRow(t, w, it.Section())
	p, ok := w.ReviewList().ActionPoint(id, reviewcomp.ActMarkLane+strconv.Itoa(int(it.Section())))
	if !ok {
		t.Fatal("premise: the section row has no box")
	}
	at := reviewPoint(w, p)
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
	for i := 0; len(w.rv.code.ticks) > 0 || w.bulkFolding(); i++ {
		if i > 400 {
			t.Fatal("premise: the section's tick never ended")
		}
		s.frame()
	}
	s.frame()
	if !unseenPainted() {
		t.Fatal("premise: a load begun after the unfold was painted before the section's tick was looked at")
	}
	n := 0
	for _, x := range w.rv.shown.Items {
		if x.Section() == it.Section() && x.State == reviewdoc.Reviewed {
			n++
		}
	}
	if n == 0 {
		t.Fatalf("premise: the section's box ticked nothing (%q)", w.Message())
	}
	if ticked(w, it.Content) {
		t.Fatalf("FALSE TICK: the section's box ticked m00.go over unsaved edits (painted load began at %d, unfold stamped %d, %q)",
			w.rv.code.startGen[w.ReviewComposite().Doc.Ledger], stamp, w.Message())
	}
}
