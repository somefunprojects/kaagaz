package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Q1 (A→B edit-then-undo): When disk moves A→B (save of B before reload lands)
// and the user undoes back to A in the buffer, the buffer equals the shown
// load's text (A) while t.doc.Modified() is true against disk (B). tabLoaded
// checks t.doc.Modified() first and counts the folded file as changed even
// though its buffer holds the load's exact text.
func TestZZP10ReDiskHashABEditThenUndoCountedChanged(t *testing.T) {
	l, s := fcSurface(t, 2)
	defer l.Close()
	w := l.W
	fcTabsCaughtUp(t, l, s, 2)

	if err := w.Open(s.h, "b/b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("b/b.go tab open", func() bool { return w.tabs["b/b.go"] != nil })
	origText := w.tabs["b/b.go"].doc.Buf.Snapshot().Text().String()

	w.codeAction(s.h, fileHeadID(t, w, "b/b.go"), "markFile")
	s.frame()
	ffFold(t, w, s, "b/b.go", true)
	if box := lateFileBox(t, w, "b/b.go"); box != view.MarkDone {
		t.Fatalf("premise: folded b/b.go box is %v, want MarkDone", box)
	}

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
	defer func() {
		testHookTreeRead = was
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	// Edit A→B and save B while the reload is held in flight.
	w.setFocus(s.h, paneLeft)
	s.until("b/b.go active", func() bool { return w.cur != nil && w.cur.path == "b/b.go" })
	if err := s.driver().GoTo("func B"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*editB*/ ")
	w.Document().Save(false)
	w.Document().WaitSave()
	s.until("post-save reload started", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	// Undo B→A in the tab: buffer now equals the load's text A.
	s.key("cmd-Z")
	s.until("buffer undone to A", func() bool {
		return w.tabs["b/b.go"].doc.Buf.Snapshot().Text().String() == origText
	})
	w.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}

	if n := len(w.changedFolded()); n != 0 {
		t.Fatalf("changedFolded() returned %d items even though buffer equals load's text after A->B save + undo", n)
	}
	if box := lateFileBox(t, w, "b/b.go"); box != view.MarkDone {
		t.Fatalf("folded b/b.go box is %v, want MarkDone when buffer equals load's text", box)
	}
}

// Q2 (tab opened after load started for a file deleted on disk): When a file
// is folded and ticked, then deleted on disk and opened in a tab after the
// load, OpenDocument reads a missing file with SeenHash() returning ok=false.
// tabLoaded treats !ok as unchanged (`if !known || !ok`), so the folded file
// box and section box falsely show MarkDone over the deleted/empty file.
func TestZZP10ReTabOpenedAfterLoadMissingFileShowsMarkDone(t *testing.T) {
	l, s := fcSurface(t, 2)
	defer l.Close()
	w := l.W
	fcTabsCaughtUp(t, l, s, 2)

	// ticked unfolded (the review compared it), then folded: a folded file
	// the review has not compared never ticks (front, ruling C)
	ff3PressSectionBox(t, w, s, reviewdoc.SectionCode)
	ffFold(t, w, s, "b/b.go", true)
	w.Run(s.h, CmdReviewReload)
	s.until("reload without b/b.go tab shown", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.code.doc == w.rv.shown && w.tabs["b/b.go"] == nil
	})
	if w.tabs["b/b.go"] != nil {
		t.Fatal("premise: b/b.go is still open in tabs")
	}

	if box := lateFileBox(t, w, "b/b.go"); box != view.MarkDone {
		t.Fatalf("premise: folded b/b.go box is %v, want MarkDone", box)
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionCode); box != view.MarkDone {
		t.Fatalf("premise: SectionCode box is %v, want MarkDone", box)
	}

	// Delete b/b.go on disk, then open b/b.go in a tab after the load.
	if err := os.Remove(filepath.Join(w.cfg.Root, "b/b.go")); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "b/b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("b/b.go tab open", func() bool { return w.tabs["b/b.go"] != nil })
	for range 3 {
		s.frame()
	}

	if box := lateFileBox(t, w, "b/b.go"); box == view.MarkDone {
		t.Fatalf("folded b/b.go box falsely shows MarkDone after file was deleted and opened empty")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionCode); box == view.MarkDone {
		t.Fatalf("SectionCode box falsely shows MarkDone after folded b/b.go was deleted and opened empty")
	}
}

// Q3 (reload landing between tick and next frame): When b/b.go is folded and
// ticked in L1 (A), and a reload L2 (reading disk change B) lands in poll()
// while a sliced build keeps cv.src.Current() on L1 (e.g., an unfold build of
// gen/g.go is already running), w.rv.shown advances to L2 while
// cv.src.Current() still paints L1. changedFolded() inspects w.rv.shown (L2)
// instead of cv.src.Current().Doc (L1), sees b/b.go's tab matches L2 (B), and
// returns empty — flashing MarkDone on L1's folded file box and section box
// over changed code (B) until L2's build finishes.
func TestZZP10ReReloadBetweenTickAndFrameFlashesMarkDone(t *testing.T) {
	l, s := fcSurface(t, 100)
	defer l.Close()
	w := l.W
	fcTabsCaughtUp(t, l, s, 100)

	if err := w.Open(s.h, "b/b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("b/b.go tab open", func() bool { return w.tabs["b/b.go"] != nil })

	// Tick SectionCode (b/b.go with it) while every file is unfolded (the
	// review compared them; a folded file it has not compared never ticks,
	// front, ruling C), then fold gen/g.go (100 items) and b/b.go.
	ff3PressSectionBox(t, w, s, reviewdoc.SectionCode)
	ffFold(t, w, s, "gen/g.go", true)
	ffFold(t, w, s, "b/b.go", true)
	if box := lateFileBox(t, w, "b/b.go"); box != view.MarkDone {
		t.Fatalf("premise: folded b/b.go box is %v, want MarkDone", box)
	}

	// Begin unfolding gen/g.go so cv.src.Building() is true (cv.src.Current()
	// remains on L1 across frames until the sliced build completes).
	w.codeAction(s.h, fileHeadID(t, w, "gen/g.go"), "foldFile")
	if !w.codeBuilding() {
		t.Fatal("premise: opening 100-item gen/g.go did not start a sliced build")
	}

	// Write B to b/b.go, take it into the tab, and wait for reload L2(B) to
	// land in w.rv.shown (polling without advancing stepCode) while gen/g.go's
	// sliced build keeps cv.src.Current() on L1.
	fcWrite(t, w.cfg.Root, "b/b.go", "package b\n\nfunc B() int {\n\treturn 999 // new-B\n}\n")
	w.CheckDisk("b/b.go")
	for end := time.Now().Add(10 * time.Second); ; {
		w.poll(s.h)
		tb := w.tabs["b/b.go"]
		merged := tb != nil && strings.Contains(tb.doc.Buf.Snapshot().Text().String(), "// new-B")
		if merged && !w.rv.loading && w.rv.shown != nil && strings.Contains(w.ReviewText(), "// new-B") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for L2(B) (merged=%v loading=%v)", merged, w.rv.loading)
		}
		time.Sleep(2 * time.Millisecond)
	}
	s.frame()

	if !w.codeBuilding() || w.ReviewComposite().Doc == w.rv.shown {
		t.Fatalf("premise: build finished before frame checked (building=%v sameDoc=%v)", w.codeBuilding(), w.ReviewComposite().Doc == w.rv.shown)
	}

	// On the painted L1 composite (built from A), b/b.go's tab already holds B.
	if box := lateFileBox(t, w, "b/b.go"); box == view.MarkDone {
		t.Fatalf("L1 composite flashed MarkDone on folded b/b.go while L2(B) was in w.rv.shown and tab held B")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionCode); box == view.MarkDone {
		t.Fatalf("L1 composite flashed MarkDone on SectionCode while L2(B) was in w.rv.shown and tab held B")
	}
}
