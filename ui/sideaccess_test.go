package ui

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Test-only shims for deleted role-projection fields and helpers so existing
// test files keep their assertions untouched under mechanical name updates.

func (w *Workspace) roleSide(p paneID) paneID {
	switch p {
	case paneLeft:
		return w.fileSide()
	case paneRight:
		return w.listSide()
	}
	return noSide
}

func (w *Workspace) paneAt(p port.Point) (paneID, port.Rect) {
	switch {
	case w.comp != nil && in(w.lay.compBox, p):
		return paneComposer, w.lay.comp
	case w.inp != nil && in(w.lay.inputBox, p):
		return paneInput, w.lay.inputText
	case w.fileSide() != noSide && in(w.fileRect(), p) && visible(w.fileRect()):
		return paneLeft, w.fileRect()
	case w.listSide() != noSide && in(w.reviewRect(), p) && visible(w.reviewRect()):
		return paneRight, w.reviewRect()
	}
	return paneNone, port.Rect{}
}

func (w *Workspace) paneList() *view.List     { return w.listView() }
func (w *Workspace) codeList() *view.List     { return w.reviewCode() }
func (w *Workspace) fileRect() port.Rect      { return w.bodyOf(w.fileSide()) }
func (w *Workspace) reviewRect() port.Rect    { return w.bodyOf(w.listSide()) }
func (w *Workspace) fileTitleRect() port.Rect { return w.headOf(w.fileSide()) }
func (w *Workspace) reviewTitleRect() port.Rect {
	return w.headOf(w.listSide())
}

func (w *Workspace) editorOf(p paneID) *view.Editor {
	switch p {
	case paneLeft:
		if fs := w.fileSide(); fs != noSide {
			return w.sides[fs].cur.ed
		}
	case paneComposer:
		if w.comp != nil {
			return w.comp.ed
		}
	case paneInput:
		if w.inp != nil {
			return w.inp.ed
		}
	}
	return nil
}

// sideDisagreements checks pure side invariants after every event and frame
// the test surface drives (checkSides, called from surface.frame, key and press).
func sideDisagreements(w *Workspace) []string {
	var out []string
	bad := func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) }
	// settled sides: what the accessors assume (settle's first half)
	if len(w.sides[paneLeft].tabs) == 0 && w.twoSides() {
		bad("unsettled: the first side is empty, the second not")
	}
	if !w.twoSides() && w.kside != paneLeft {
		bad("unsettled: one side, kside %d", w.kside)
	}
	if w.kside != paneLeft && w.kside != paneRight {
		bad("kside %d is no side", w.kside)
	}
	for p := range w.sides {
		if s := &w.sides[p]; len(s.tabs) > 0 && (s.cur == nil || w.whereIs(s.cur) != paneID(p)) {
			bad("unsettled: side %d shows no tab of its own", p)
		}
	}
	if !w.twoSides() && w.lay.tab[paneRight] != nil {
		bad("one side but lay.tab[paneRight] is non-nil")
	}
	if w.held() != w.keysHeld() {
		bad("held %v, keysHeld %v", w.held(), w.keysHeld())
	}
	if fs := w.fileSide(); fs != noSide {
		switch v := w.sides[fs].cur; v.kind {
		case kindFile:
			if w.cur != v.file || v.file.ed != v.ed {
				bad("cur is not the file the file side shows (or not its view)")
			}
		case kindKeys:
			if iv := w.viewIn(w.cur, fs); iv == nil || w.cur.ed != iv.ed {
				bad("cur is not a file of the file side behind its Keys tab")
			}
		}
	} else if w.anyFile() != nil {
		if v := w.fileTab(w.cur); v == nil || w.cur.ed != v.ed {
			bad("no file side: cur is not a file tab while one is open")
		}
	}
	if (w.capture == paneLeft || w.capture == paneRight) && (w.sideOf(w.capture) == nil || w.sides[w.capture].cur == nil) {
		bad("capture %v names a side with no tab", sideName(w.capture))
	}
	if (w.capture == paneLeft || w.capture == paneRight) && w.captureTab != nil && w.sides[w.capture].cur != w.captureTab {
		bad("capture %v captureTab does not match side's cur", sideName(w.capture))
	}
	return out
}

func sideName(p paneID) string {
	switch p {
	case paneLeft:
		return "0/file"
	case paneRight:
		return "1/list"
	case noSide:
		return "none"
	case paneNone:
		return "held"
	}
	return fmt.Sprint(int(p))
}

// sidesLog: with KAAGAZ_SIDES_LOG set to a file, checkSides appends each
// disagreement there instead of failing (a survey of the whole package).
var sidesLog struct {
	sync.Mutex
	f *os.File
}

// checkSides fails the test (or logs, see sidesLog) if the accessors and the
// role cache disagree at this moment (at: what just ran).
func checkSides(s *surface, at string) {
	if s == nil || s.w == nil || s.sidesOff {
		return
	}
	d := sideDisagreements(s.w)
	if len(d) == 0 {
		return
	}
	msg := fmt.Sprintf("%s: after %s: %s", s.t.Name(), at, strings.Join(d, "; "))
	if path := os.Getenv("KAAGAZ_SIDES_LOG"); path != "" {
		sidesLog.Lock()
		defer sidesLog.Unlock()
		if sidesLog.f == nil {
			f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				s.t.Fatal(err)
			}
			sidesLog.f = f
		}
		fmt.Fprintln(sidesLog.f, msg)
		return
	}
	s.t.Helper()
	s.t.Fatalf("side accessors disagree with the role cache: %s", msg)
}

// agree fails t unless the accessors and the role cache agree now.
func agree(t *testing.T, w *Workspace, at string) {
	t.Helper()
	if d := sideDisagreements(w); len(d) > 0 {
		t.Fatalf("after %s: %s", at, strings.Join(d, "; "))
	}
}

// kinds is what each side shows now, for setup checks: "file|review".
func kinds(w *Workspace) string {
	var out []string
	for p := range w.sides {
		if v := w.sides[p].cur; v != nil {
			out = append(out, v.kind.String())
		}
	}
	return strings.Join(out, "|")
}

func wantKinds(t *testing.T, w *Workspace, want string) {
	t.Helper()
	if got := kinds(w); got != want {
		t.Fatalf("setup: sides show %q, want %q", got, want)
	}
}

// The layouts the role cache is hardest on, each with the keys moved
// between its sides: the accessors answer as the cache does after every
// step (checkSides runs inside key and frame; agree states it here too).
func TestSideAccessorsAgreeInEveryLayout(t *testing.T) {
	steps := []struct {
		name  string
		make  func(t *testing.T, w *Workspace, s *surface)
		kinds string
	}{
		{"file and review", func(t *testing.T, w *Workspace, s *surface) {}, "file|review"},
		{"a document in both sides", func(t *testing.T, w *Workspace, s *surface) { s.key("cmd-\\") }, "file|file"},
		{"review alone", func(t *testing.T, w *Workspace, s *surface) { s.key("cmd-alt-R"); s.key("ctrl-cmd-left") }, "review"},
		{"results alone", func(t *testing.T, w *Workspace, s *surface) {
			s.key("cmd-alt-R")
			s.key("cmd-W")
			s.searchFor("beta")
			s.key("ctrl-cmd-left")
		}, "results"},
		{"keys over the file side", func(t *testing.T, w *Workspace, s *surface) { s.key("cmd-shift-/") }, "keys|review"},
		{"keys over the list side", func(t *testing.T, w *Workspace, s *surface) { s.key("cmd-alt-R"); s.key("cmd-shift-/") }, "file|keys"},
		{"keys alone", func(t *testing.T, w *Workspace, s *surface) { s.key("cmd-alt-R"); s.key("cmd-W"); s.key("cmd-shift-/") }, "keys"},
		{"two file sides", func(t *testing.T, w *Workspace, s *surface) {
			s.key("cmd-alt-R")
			s.key("cmd-W")
			s.open("b.go")
			s.key("ctrl-cmd-right")
		}, "file|file"},
		{"two list sides", func(t *testing.T, w *Workspace, s *surface) {
			s.searchFor("beta") // beside the review, with the keys
			s.key("ctrl-cmd-left")
		}, "results|review"},
		{"turned", func(t *testing.T, w *Workspace, s *surface) { s.key("cmd-alt-shift-\\") }, "file|review"},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			w, s, f := newSearch(t)
			searchHits(w, s, f, "beta")
			s.open("b.go")
			s.open("a.go")
			st.make(t, w, s)
			s.settle()
			wantKinds(t, w, st.kinds)
			agree(t, w, "setup")
			for i := 0; i < 3; i++ {
				s.key("cmd-alt-\\") // the other side, and back, and over
				s.frame()
				agree(t, w, "cmd-alt-\\")
			}
			for _, k := range []string{"cmd-shift-]", "cmd-shift-[", "cmd-\\", "ctrl-cmd-right", "ctrl-cmd-left", "cmd-alt-shift-\\", "cmd-W", "cmd-W"} {
				s.key(k)
				agree(t, w, k)
				s.settle()
				agree(t, w, k+", settled")
			}
		})
	}
}

// A side losing its last tab: the second (its tab moved to the first),
// then the first (its tab moved to the second: the second becomes the
// first, renumbered).
func TestSideAccessorsAgreeWhenASideCloses(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-alt-R")
	s.key("ctrl-cmd-left") // the review to the first side: the second side goes
	agree(t, w, "the second side emptied")
	s.settle()
	wantKinds(t, w, "review")
	agree(t, w, "the second side emptied, settled")
	s.key("ctrl-cmd-right") // the review to a second side again
	s.settle()
	wantKinds(t, w, "file|review")
	s.key("cmd-alt-\\")
	s.frame()
	if w.kside != paneLeft {
		t.Fatalf("setup: keys side %d", w.kside)
	}
	s.key("ctrl-cmd-right") // the first side's last tab to the second: renumbered
	agree(t, w, "the first side emptied")
	s.settle()
	if w.twoSides() || len(w.sides[paneLeft].tabs) != 2 {
		t.Fatalf("setup: L %q R %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
	agree(t, w, "the first side emptied, settled")
}

// A restart puts the sides back and the keys in the second side.
func TestSideAccessorsAgreeAfterARestart(t *testing.T) {
	w, s, _ := newSearch(t)
	if err := w.Open(nopHost{}, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.touches, w.placed = 0, false // as a session's restore finds it: no one acted yet
	w.PutSides([]string{"a.go"}, SideState{Tabs: []TabState{{Path: "b.go"}}, Active: 0}, SidesLayout{Share: 0.5, ReviewSide: 0})
	agree(t, w, "PutSides")
	w.PutKeysSide(1)
	agree(t, w, "PutKeysSide(1)")
	s.settle()
	if w.kside != paneRight {
		t.Fatalf("setup: keys side %d, sides %q", w.kside, kinds(w))
	}
	agree(t, w, "restart, settled")
}

// A host's Open while the keys are on the review, and a lookup answering
// into the other side.
func TestSideAccessorsAgreeOnHostOpenAndLookup(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-alt-R")
	s.frame()
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	agree(t, w, "a host's Open, keys on the review")
	s.settle()
	agree(t, w, "a host's Open, settled")

	r := tabsERig(t, 2000)
	r.key("cmd-\\")
	right := r.w.viewIn(r.w.tabs["a.go"], paneRight)
	if right == nil {
		t.Fatal("setup: no second view")
	}
	r.lookUp(right.ed, "Helper")
	agree(t, r.w, "a lookup into the other side")
	r.key("esc")
	agree(t, r.w, "esc back to the asker")
}

// The R84 hold: a refusal off code holds the review's keys, a press on
// code releases them; a comment box opened from the review, closed by esc,
// and the hold hostComposer leaves (focus paneNone) moved by a side key.
func TestSideAccessorsAgreeThroughTheHold(t *testing.T) {
	r := newR801(t)
	w := r.w
	r.press(r.head(), 1)
	r.frames()
	r.s.driver().Type("z") // off code: refused
	r.frames()
	agree(t, w, "typing refused off code")
	r.cmdK() // a comment key off code: refused
	r.frames()
	agree(t, w, "a comment key refused off code")
	w.Run(r.s.h, CmdFilePane)
	end := w.cur.doc.Buf.Snapshot().Text().Len()
	w.cur.ed.SelectRange(paneHost{r.s.h}, end, end) // past the last line
	r.s.settle()
	w.Run(r.s.h, CmdComment) // refused: the keys held off the code (holdKeys)
	if !w.held() || w.keysRole() != paneNone {
		t.Fatalf("setup: not held (%q), focus %d", w.Message(), w.keysRole())
	}
	agree(t, w, "a refused comment key held the keys")
	if err := w.Open(r.s.h, "b.txt", nil); err != nil { // a host's Open keeps the hold
		t.Fatal(err)
	}
	r.frames()
	agree(t, w, "a host's Open while held")
	r.s.key("cmd-alt-\\") // a side key while held: the review
	r.frames()
	agree(t, w, "a side key while held")
	r.press(r.code, 1)
	r.frames()
	if w.held() {
		t.Fatalf("setup: a press on code did not release the hold (%q)", w.Message())
	}
	agree(t, w, "the hold released")
	r.press(r.removed(), 1)
	r.frames()
	if w.comp == nil {
		t.Fatalf("setup: no comment box (%q)", w.Message())
	}
	agree(t, w, "the comment box open")
	r.s.key("esc")
	r.frames()
	agree(t, w, "the comment box closed")
	w.holdOff(false) // held off, as hostComposer leaves it
	agree(t, w, "held off")
	r.s.key("cmd-alt-\\")
	r.frames()
	agree(t, w, "a side key while held")
}

// Same-class attacks for roles-1 review BIGs: stale rects for closed file or
// results roles between frames, direct w.focus writes to absent roles followed
// by syncFocus, and closing a comment box opened from results in one side.
func TestSideAccessorsStaleRectsAndAbsentFocus(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}

	t.Run("StaleFileRectBetweenFrames", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.settle()
		wantKinds(t, w, "file|review")
		fileRect, fileTitle := w.fileRect(), w.fileTitleRect()
		if !visible(fileRect) {
			t.Fatal("setup: file rect not visible")
		}
		// Move review over the file in side 0 without running a frame: fs == noSide.
		s.key("cmd-alt-R")
		s.key("ctrl-cmd-left")
		wantKinds(t, w, "review")
		if w.fileSide() != noSide {
			t.Fatalf("setup: fileSide = %v, want none", sideName(w.fileSide()))
		}
		pts := []port.Point{mid(fileRect)}
		if visible(fileTitle) {
			pts = append(pts, mid(fileTitle))
		}
		for _, pt := range pts {
			w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pt})
			w.Event(s.h, port.ScrollEvent{Pos: pt, Delta: port.Point{Y: 20}})
			w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt})
			w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Button: port.ButtonPrimary, Pos: pt})
			w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
			if w.capture != paneNone {
				t.Fatalf("capture=%v after press in stale file rect", sideName(w.capture))
			}
			agree(t, w, "stale file rect pointer events")
		}
	})

	t.Run("StaleResultsRectBetweenFrames", func(t *testing.T) {
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.key("cmd-alt-R")
		s.key("cmd-W") // close review so only file remains
		s.searchFor("beta")
		s.settle()
		wantKinds(t, w, "file|results")
		revRect, revTitle := w.reviewRect(), w.reviewTitleRect()
		if !visible(revRect) {
			t.Fatal("setup: results rect not visible")
		}
		// Close results without running a frame: ls == noSide.
		s.key("cmd-W")
		wantKinds(t, w, "file")
		if w.listSide() != noSide {
			t.Fatalf("setup: listSide = %v, want none", sideName(w.listSide()))
		}
		pts := []port.Point{mid(revRect)}
		if visible(revTitle) {
			pts = append(pts, mid(revTitle))
		}
		for _, pt := range pts {
			w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pt})
			w.Event(s.h, port.ScrollEvent{Pos: pt, Delta: port.Point{Y: 20}})
			w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt})
			w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
			if w.capture != paneNone {
				t.Fatalf("capture=%v after press in stale results rect", sideName(w.capture))
			}
			agree(t, w, "stale results rect pointer events")
		}
	})

	t.Run("DirectFocusWriteToAbsentRole", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.settle()
		// Move review over file -> review alone (fs == noSide).
		s.key("cmd-alt-R")
		s.key("ctrl-cmd-left")
		s.settle()
		wantKinds(t, w, "review")
		w.setFocus(s.h, paneLeft)
		w.syncFocus(s.h)
		agree(t, w, "setFocus(paneLeft) with fs==noSide")

		// Close review -> file alone (ls == noSide).
		s.key("cmd-alt-R")
		s.key("cmd-W")
		s.settle()
		wantKinds(t, w, "file")
		w.setFocus(s.h, paneRight)
		w.syncFocus(s.h)
		agree(t, w, "setFocus(paneRight) with ls==noSide")
	})

	t.Run("CloseComposerFromResultsInOneSide", func(t *testing.T) {
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.key("cmd-alt-R")
		s.key("cmd-W")
		s.searchFor("beta")
		s.key("ctrl-cmd-left") // results and file share side 0
		s.settle()
		wantKinds(t, w, "results")
		// Simulate opening a comment box from results into the file tab in the same side.
		w.setCur(paneLeft, w.fileTab(w.cur))
		w.settle()
		s.frame()
		w.Run(s.h, CmdComment)
		if w.comp == nil {
			t.Fatalf("setup: no comment box (%q)", w.Message())
		}
		w.comp.backSide, w.comp.backList = paneLeft, true
		s.frame()
		wantKinds(t, w, "file")
		s.key("esc")
		s.settle()
		agree(t, w, "closeComposer with back=paneRight when results hidden in same side")
	})
}

// Step 2 attacks: Keys tab over file vs list, R84 hold and comment box open,
// results and review in opposite sides, document in both sides, find/replace
// from results vs review, and cmd-click / press aim on results vs review.
func TestStep2FocusAccessorsAttacks(t *testing.T) {
	// 1. Keys tab over a file side and over a list side (D11 preserved).
	t.Run("KeysOverFileAndList", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.key("cmd-alt-R")
		s.frame()
		// Keys over file side (side 0 has a.go).
		w.focusSide(s.h, paneLeft)
		w.openKeys(s.h)
		s.frame()
		if !w.focusIs(kindKeys) || w.focusedResults() != nil || w.focusedList() != nil || w.focusedCode() != nil {
			t.Fatalf("keys over file: kind=%v res=%v list=%v code=%v", w.focusIs(kindKeys), w.focusedResults(), w.focusedList(), w.focusedCode())
		}
		if w.foldKey(s.h, CmdFoldItem) || w.excerptKey(CmdExcerptAbove) {
			t.Fatalf("fold/excerpt ran on Keys tab over file")
		}
		agree(t, w, "keys over file")
		s.key("cmd-W") // close Keys tab
		s.frame()

		// Keys over list side (side 1 has only the review): D11 reads as review for esc.
		w.focusSide(s.h, paneRight)
		w.openKeys(s.h)
		s.frame()
		if w.keysRole() != paneRight || !w.focusIs(kindKeys) || w.focusIs(kindReview) {
			t.Fatalf("keys over list: focus=%d kindKeys=%v kindReview=%v", w.keysRole(), w.focusIs(kindKeys), w.focusIs(kindReview))
		}
		if w.focusedList() != nil || w.focusedCode() != nil || w.focusedResults() != nil {
			t.Fatalf("keys over list: expected nil list/code/results")
		}
		if ed, _ := w.saveEditor(); ed != nil {
			t.Fatalf("keys over list: saveEditor returned %v", ed)
		}
		if w.foldKey(s.h, CmdFoldItem) || w.excerptKey(CmdExcerptAbove) {
			t.Fatalf("fold/excerpt ran on Keys tab over list")
		}
		agree(t, w, "keys over list")
		s.key("esc") // Keys tab esc returns to its back tab (the review on side 1)
		s.frame()
		if !w.focusIs(kindReview) {
			t.Fatalf("esc from Keys over list did not return to review (kinds=%s)", kinds(w))
		}
		agree(t, w, "esc from keys to review")
		w.Event(s.h, port.KeyRelease{Key: port.KeyEscape}) // release esc from leaving Keys tab (R85b)
		s.key("esc")                                       // esc from review returns to the file side
		s.frame()
		if w.kside != paneLeft {
			t.Fatalf("esc from review did not return to file side (kside=%d focus=%d kinds=%s)", w.kside, w.keysRole(), kinds(w))
		}
		agree(t, w, "esc from review to file")
	})

	// 2. R84 hold (focus==paneNone) and comment box open, then each key.
	t.Run("HoldAndCommentBox", func(t *testing.T) {
		r := newR801(t)
		w := r.w
		// Hold via holdOff.
		w.holdOff(false)
		if !w.held() || !w.keysHeld() {
			t.Fatalf("expected held")
		}
		if ed, _ := w.caretEditor(); ed != nil {
			t.Fatalf("caretEditor while held: %v", ed)
		}
		if ed, _ := w.defTarget(); ed != nil {
			t.Fatalf("defTarget while held: %v", ed)
		}
		if w.hostItem() != 0 || w.onCopy() {
			t.Fatalf("hostItem/onCopy while held")
		}
		for _, cmd := range []string{CmdMarkReviewed, CmdItemToFile, CmdItemNext, CmdFoldItem, CmdMbEnter, CmdExcerptAbove} {
			if w.Run(r.s.h, cmd) {
				t.Fatalf("command %s ran while held", cmd)
			}
		}
		agree(t, w, "keys while held")

		// Open comment box from review code line.
		r.press(r.code, 1)
		r.frames()
		r.press(r.removed(), 1)
		r.frames()
		if w.comp == nil || w.target() != paneComposer {
			t.Fatalf("setup: comment box not open (comp=%v target=%d)", w.comp != nil, w.target())
		}
		if ed, _ := w.caretEditor(); ed != nil {
			t.Fatalf("caretEditor with comment box open: %v", ed)
		}
		if ed, _ := w.defTarget(); ed != nil {
			t.Fatalf("defTarget with comment box open: %v", ed)
		}
		if w.hostItem() != 0 {
			t.Fatalf("hostItem with comment box open: %v", w.hostItem())
		}
		agree(t, w, "comment box open")
	})

	// 3. Results and review both open in different sides, keys on each;
	// plus find/replace opened from results vs review.
	t.Run("ResultsAndReviewOppositeSides", func(t *testing.T) {
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.open("b.go")
		s.open("a.go")
		s.searchFor("beta")
		s.key("ctrl-cmd-left")
		s.settle()
		wantKinds(t, w, "results|review")

		// Keys on results side (side 0).
		w.focusSide(s.h, paneLeft)
		s.frame()
		if !w.focusIs(kindResults) || w.focusedResults() == nil || w.focusedCode() != nil || w.focusIs(kindReview) {
			t.Fatalf("on results: isRes=%v res=%v code=%v isRev=%v", w.focusIs(kindResults), w.focusedResults() != nil, w.focusedCode() != nil, w.focusIs(kindReview))
		}
		if w.Run(s.h, CmdMarkReviewed) || w.Run(s.h, CmdItemToFile) {
			t.Fatalf("review-only command ran while keys on results")
		}
		// Find in results opens a results slot.
		w.Run(s.h, CmdFind)
		s.frame()
		if w.inp == nil || w.inp.pane != paneRight || w.inp.mb != w.focusedResults() {
			t.Fatalf("find in results: inp=%v", w.inp)
		}
		s.key("esc")
		s.frame()
		agree(t, w, "results side")

		// Keys on review side (side 1).
		w.focusSide(s.h, paneRight)
		s.frame()
		if !w.focusIs(kindReview) || w.focusedResults() != nil {
			t.Fatalf("on review: isRev=%v res=%v", w.focusIs(kindReview), w.focusedResults() != nil)
		}
		if w.Run(s.h, CmdMbEnter) {
			t.Fatalf("CmdMbEnter ran while keys on review")
		}
		if p, _ := w.findPane(); p != paneRight || w.listResults() != nil { // the review's list (reviewfind.go)
			t.Fatalf("findPane on review: got %d, results %v; want the review's", p, w.listResults() != nil)
		}
		agree(t, w, "review side")
	})

	// 4. Document in both sides: accessors report file, not list.
	t.Run("DocInBothSides", func(t *testing.T) {
		r := tabsERig(t, 2000)
		w := r.w
		r.key("cmd-\\")
		for _, side := range []paneID{paneLeft, paneRight} {
			w.focusSide(r.h, side)
			r.frame()
			if !w.focusIs(kindFile) || w.focusedResults() != nil || w.focusedList() != nil || w.focusedCode() != nil {
				t.Fatalf("side %d: expected file focus, no list", side)
			}
			if ed, _ := w.defTarget(); ed != w.sides[side].cur.ed {
				t.Fatalf("side %d: defTarget=%v want %v", side, ed, w.sides[side].cur.ed)
			}
			agree(t, w, fmt.Sprintf("doc in both sides, side %d", side))
		}
	})
}

// Step 3 attacks: file-focus accessors with the same file in both sides (two
// views, different carets, non-ASCII typing/paste, goto, find, comment, save,
// defTarget, outline, input before next frame), Keys tab over a file side
// (D11), unfocused file role while keys are on a list, and R84 hold / boxes.
func TestStep3FileFocusAccessorsAttacks(t *testing.T) {
	t.Run("SameFileBothSides", func(t *testing.T) {
		r := tabsERig(t, 2000)
		w := r.w
		r.key("cmd-\\")
		r.frame()
		left := w.viewIn(w.tabs["a.go"], paneLeft)
		right := w.viewIn(w.tabs["a.go"], paneRight)
		if left == nil || right == nil || left.ed == right.ed {
			t.Fatalf("setup: expected two distinct views of a.go")
		}
		// Distinct carets in the two views.
		left.ed.SelectRange(paneHost{r.h}, 0, 0)
		end := w.tabs["a.go"].doc.Buf.Snapshot().Text().Len()
		right.ed.SelectRange(paneHost{r.h}, end, end)

		for _, tc := range []struct {
			side paneID
			ed   *view.Editor
			txt  string
		}{
			{paneLeft, left.ed, "αβ"},
			{paneRight, right.ed, "日本"},
		} {
			// Switch side and act BEFORE running a frame.
			w.focusSide(r.h, tc.side)
			if w.focusedFile() != w.tabs["a.go"] || w.focusedEditor() != tc.ed || w.targetEditor() != tc.ed {
				t.Fatalf("side %d: focusedFile=%v focusedEditor=%v targetEditor=%v want %v", tc.side, w.focusedFile(), w.focusedEditor(), w.targetEditor(), tc.ed)
			}
			if w.keysOwner() != tc.ed {
				t.Fatalf("side %d: keysOwner=%v want %v", tc.side, w.keysOwner(), tc.ed)
			}
			if ed, tab := w.defTarget(); ed != tc.ed || tab != w.tabs["a.go"] {
				t.Fatalf("side %d: defTarget=(%v,%v)", tc.side, ed, tab)
			}
			if ed, tab := w.caretEditor(); ed != tc.ed || tab != w.tabs["a.go"] {
				t.Fatalf("side %d: caretEditor=(%v,%v)", tc.side, ed, tab)
			}
			// Type non-ASCII before next frame -> lands in the focused view's caret.
			r.typeText(tc.txt)
			if !strings.Contains(w.tabs["a.go"].doc.Buf.Snapshot().Text().String(), tc.txt) {
				t.Fatalf("side %d: typed %q did not land in document", tc.side, tc.txt)
			}
			if !w.tabs["a.go"].doc.Modified() {
				t.Fatalf("side %d: expected document modified", tc.side)
			}
			// Paste goes to the focused view.
			w.Event(r.h, port.PasteEvent{Text: "!"})
			// Go-to-line opens over the focused file and jumps its caret.
			if !w.Run(r.h, CmdGoToLine) || w.inp == nil || w.inp.kind != inputGoto {
				t.Fatalf("side %d: CmdGoToLine did not open", tc.side)
			}
			if w.targetEditor() != w.inp.ed {
				t.Fatalf("side %d: targetEditor during goto != inp.ed", tc.side)
			}
			r.typeText("1")
			r.key("enter")
			r.frame()
			if tc.ed.Selections().Main().Head != 0 {
				t.Fatalf("side %d: goto 1 did not move focused view caret to 0 (head=%d)", tc.side, tc.ed.Selections().Main().Head)
			}
			agree(t, w, fmt.Sprintf("same file both sides, side %d", tc.side))
		}
	})

	t.Run("KeysOverFileSideD11", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.frame()
		w.focusSide(s.h, paneLeft)
		w.openKeys(s.h)
		s.frame()
		if w.keysRole() != paneLeft || !w.focusIs(kindKeys) {
			t.Fatalf("setup: focus=%d kindKeys=%v", w.keysRole(), w.focusIs(kindKeys))
		}
		if w.focusedFile() != nil || w.focusedEditor() != nil || w.targetEditor() != nil {
			t.Fatalf("keys over file: expected nil focusedFile/focusedEditor/targetEditor")
		}
		if w.focusedKeys() == nil || w.keysFocused() != w.focusedKeys() {
			t.Fatalf("keys over file: focusedKeys=%v keysFocused=%v", w.focusedKeys(), w.keysFocused())
		}
		if got := w.Focus(); got != "keys" {
			t.Fatalf("Focus()=%q want keys", got)
		}
		if w.winFocused {
			if got := w.CaretIn(); got != "keys" {
				t.Fatalf("CaretIn()=%q want keys", got)
			}
		}
		before := w.cur.doc.Buf.Snapshot().Text().String()
		s.typeText("find")
		w.Event(s.h, port.PasteEvent{Text: "x"})
		if after := w.cur.doc.Buf.Snapshot().Text().String(); after != before {
			t.Fatalf("typing/paste on Keys tab mutated hidden file")
		}
		if w.openGoto(s.h) || w.showOutline(s.h) {
			t.Fatalf("openGoto/showOutline succeeded on Keys tab over file")
		}
		agree(t, w, "keys over file side D11")
	})

	t.Run("UnfocusedFileWhileKeysOnList", func(t *testing.T) {
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.searchFor("beta")
		s.settle()
		// Keys on results in side 1, file a.go in side 0.
		if !w.focusIs(kindResults) {
			t.Fatalf("setup: expected keys on results, got %s", kinds(w))
		}
		if w.focusedFile() != nil || w.focusedEditor() != nil || w.targetEditor() != nil {
			t.Fatalf("keys on results: expected nil focused file/editor")
		}
		if w.cur == nil || w.cur.path != "a.go" {
			t.Fatalf("unfocused w.cur changed: %v", w.cur)
		}
		agree(t, w, "keys on results with file in other side")
	})

	t.Run("HoldAndBoxesGateFileAccessors", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.frame()
		// R84 hold.
		w.holdOff(false)
		if w.targetEditor() != nil || w.keysFocused() != nil {
			t.Fatalf("while held: targetEditor=%v keysFocused=%v", w.targetEditor(), w.keysFocused())
		}
		if ed, _ := w.caretEditor(); ed != nil {
			t.Fatalf("caretEditor while held: %v", ed)
		}
		if ed, _ := w.defTarget(); ed != nil {
			t.Fatalf("defTarget while held: %v", ed)
		}
		if w.openGoto(s.h) || w.showOutline(s.h) || w.Run(s.h, CmdFollow) {
			t.Fatalf("file command ran while held")
		}
		agree(t, w, "file commands while held")

		// Release hold to file, open each input slot (find, search, quickopen, gotoline).
		w.focusSide(s.h, paneLeft)
		s.frame()
		for _, cmd := range []string{CmdFind, CmdSearch, CmdQuickOpen, CmdGoToLine} {
			w.Run(s.h, cmd)
			s.frame()
			if w.inp == nil || w.target() != paneInput || w.targetEditor() != w.inp.ed || w.keysFocused() != nil {
				t.Fatalf("slot %s: inp=%v target=%d targetEd=%v", cmd, w.inp != nil, w.target(), w.targetEditor())
			}
			s.key("esc")
			w.Event(s.h, port.KeyRelease{Key: port.KeyEscape})
			s.frame()
			agree(t, w, "after closing "+cmd)
		}

		// Open comment box on file.
		w.Run(s.h, CmdComment)
		s.frame()
		if w.comp == nil || w.target() != paneComposer || w.targetEditor() != w.comp.ed || w.keysFocused() != nil {
			t.Fatalf("comment box: comp=%v target=%d targetEd=%v", w.comp != nil, w.target(), w.targetEditor())
		}
		s.key("esc")
		s.frame()
		agree(t, w, "after closing comment box")
	})

	t.Run("GotoFromInputOverResultsAndNoFileSide", func(t *testing.T) {
		// Go to line opened over QuickOpen/Search while keys are on results.
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.searchFor("beta")
		s.settle()
		if !w.focusIs(kindResults) {
			t.Fatalf("setup: expected keys on results, got %s", kinds(w))
		}
		ed := w.cur.ed
		ed.SelectRange(paneHost{s.h}, 0, 0)
		wantOff := ed.TextView().Text.LineStart(1)

		w.Run(s.h, CmdQuickOpen)
		s.frame()
		if !w.Run(s.h, CmdGoToLine) || w.inp == nil || w.inp.kind != inputGoto {
			t.Fatalf("setup: CmdGoToLine did not open over QuickOpen from results")
		}
		s.typeText("2")
		s.key("enter")
		s.frame()
		if got := ed.Selections().Main().Head; got != wantOff {
			t.Fatalf("goto 2 from QuickOpen over results: caret=%d want %d", got, wantOff)
		}
		agree(t, w, "goto 2 from QuickOpen over results")

		// Invalid input from QuickOpen over results reports error.
		w.Run(s.h, CmdQuickOpen)
		s.frame()
		if !w.Run(s.h, CmdGoToLine) || w.inp == nil || w.inp.kind != inputGoto {
			t.Fatalf("setup: CmdGoToLine did not open over QuickOpen from results")
		}
		s.typeText("nope")
		s.key("enter")
		s.frame()
		if !strings.Contains(w.Message(), "Invalid line number") {
			t.Fatalf("goto invalid from QuickOpen over results: msg=%q", w.Message())
		}
		agree(t, w, "goto invalid from QuickOpen over results")

		// Search from results opens over results (inp.pane == paneRight), so CmdGoToLine is refused.
		w.Run(s.h, CmdSearch)
		s.frame()
		if w.Run(s.h, CmdGoToLine) {
			t.Fatalf("CmdGoToLine succeeded over Search from results (inp.pane=%d)", w.inp.pane)
		}
		s.key("esc")
		s.frame()
		agree(t, w, "goto refused over Search from results")

		// Go to line when no file side exists (review alone, fs == noSide):
		// refused cleanly.
		w2, s2, _ := newSearch(t)
		s2.key("cmd-alt-R")
		s2.key("ctrl-cmd-left")
		s2.settle()
		wantKinds(t, w2, "review")
		if w2.Run(s2.h, CmdGoToLine) {
			t.Fatalf("CmdGoToLine succeeded when fs == noSide")
		}
		agree(t, w2, "goto refused when fs == noSide")
	})
}

// Step 4 attacks: unified focus writers (focusSide, setFocus, holdOff,
// unholdKeys) across R84 hold/un-hold on file/review/results, comment box and
// input slot closes in 1-side and 2-side layouts (including vanished origin),
// PutKeysSide restart focus, and nav back/forward across sides.
func TestStep4FocusWritersAttacks(t *testing.T) {
	t.Run("HoldAndUnholdFileReviewResults", func(t *testing.T) {
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.frame()

		// Hold on file -> unhold returns to file.
		w.focusSide(s.h, paneLeft)
		w.holdOff(false)
		w.again = true
		if !w.held() || !w.keysHeld() {
			t.Fatalf("expected held on file")
		}
		w.unholdKeys(s.h)
		if w.held() || w.kside != paneLeft || w.keysRole() != paneLeft {
			t.Fatalf("unhold on file: held=%v kside=%d focus=%d", w.held(), w.kside, w.keysRole())
		}
		agree(t, w, "unhold on file")

		// Hold while keys on review (side 1) with file in side 0 -> unhold moves to file side (D10).
		w.focusSide(s.h, paneRight)
		w.holdOff(false)
		w.unholdKeys(s.h)
		if w.held() || w.kside != paneLeft || w.keysRole() != paneLeft {
			t.Fatalf("unhold on review with file in other side: held=%v kside=%d focus=%d", w.held(), w.kside, w.keysRole())
		}
		agree(t, w, "unhold on review with file in other side")

		// Hold on review alone (fs == noSide) -> unhold stays on review.
		s.key("cmd-alt-R")
		s.key("ctrl-cmd-left")
		s.settle()
		wantKinds(t, w, "review")
		w.holdOff(false)
		w.unholdKeys(s.h)
		if w.held() || w.kside != paneLeft || w.keysRole() != paneRight {
			t.Fatalf("unhold on review alone: held=%v kside=%d focus=%d", w.held(), w.kside, w.keysRole())
		}
		agree(t, w, "unhold on review alone")

		// Hold via list OffText/Refused on results -> unhold clears flags on results.
		s.searchFor("beta")
		s.settle()
		if !w.focusIs(kindResults) {
			t.Fatalf("setup: expected keys on results, got %s", kinds(w))
		}
		w.holdKeys()
		if !w.held() || !w.keysHeld() {
			t.Fatalf("expected held on results")
		}
		w.unholdKeys(s.h)
		if w.held() || !w.focusIs(kindResults) {
			t.Fatalf("unhold on results: held=%v isRes=%v", w.held(), w.focusIs(kindResults))
		}
		agree(t, w, "unhold on results")
	})

	t.Run("CloseComposerAndInputReturnKeys", func(t *testing.T) {
		// 2-side: composer opened from review returns keys to review.
		r := newR801(t)
		w := r.w
		r.press(r.code, 1)
		r.frames()
		r.cmdK()
		r.frames()
		if w.comp == nil || !w.comp.backList {
			t.Fatalf("setup: comp=%v backList=%v", w.comp != nil, w.comp)
		}
		r.s.key("esc")
		r.frames()
		if w.kside != paneRight || w.keysRole() != paneRight {
			t.Fatalf("2-side closeComposer: kside=%d focus=%d want 1/1", w.kside, w.keysRole())
		}
		agree(t, w, "2-side closeComposer")

		// Input slot (find) when origin side vanishes before closeInput(keep=true).
		w2, s, _ := newSearch(t)
		s.settle()
		w2.focusSide(s.h, paneLeft)
		w2.Run(s.h, CmdFind)
		s.frame()
		if w2.inp == nil {
			t.Fatalf("setup: no find slot")
		}
		// Simulate origin side 1 vanishing while slot is open.
		w2.inp.from = paneRight
		w2.closeView(s.h, paneRight, w2.sides[paneRight].cur)
		w2.closeInput(s.h, true)
		if w2.kside != paneLeft || w2.keysRole() != paneLeft {
			t.Fatalf("closeInput after origin side vanished: kside=%d focus=%d", w2.kside, w2.keysRole())
		}
		agree(t, w2, "closeInput after origin side vanished")
	})

	t.Run("SetFocusAndPutKeysSide", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.open("b.go")
		s.settle()
		w.touches, w.placed = 0, false
		w.PutSides([]string{"a.go"}, SideState{Tabs: []TabState{{Path: "b.go"}}, Active: 0}, SidesLayout{Share: 0.5, ReviewSide: 0})
		w.PutKeysSide(1)
		if w.kside != paneRight || !w.placed {
			t.Fatalf("PutKeysSide(1): kside=%d placed=%v", w.kside, w.placed)
		}
		w.PutKeysSide(0) // ignored once placed
		if w.kside != paneRight {
			t.Fatalf("second PutKeysSide(0) moved kside to %d", w.kside)
		}
		agree(t, w, "PutKeysSide")

		// setFocus to hidden role shows it; to absent role is a clean no-op.
		w.setFocus(s.h, paneRight) // no list tab exists yet: no-op
		agree(t, w, "setFocus(paneRight) with no list")
		w.setFocus(s.h, paneLeft)
		agree(t, w, "setFocus(paneLeft)")
	})

	t.Run("NavBackForwardAcrossSides", func(t *testing.T) {
		r := tabsERig(t, 2000)
		w := r.w
		r.key("cmd-\\")
		r.frame()
		w.focusSide(r.h, paneRight)
		end := w.tabs["a.go"].doc.Buf.Snapshot().Text().Len()
		w.jumpTo(r.h, w.focusedEditor(), end, end)
		r.frame()
		w.focusSide(r.h, paneLeft)
		r.frame()
		w.Run(r.h, CmdNavBack)
		r.frame()
		agree(t, w, "nav back across sides")
		w.Run(r.h, CmdNavForward)
		r.frame()
		agree(t, w, "nav forward across sides")
	})
}

// Step 5a attacks: unfocused role-side accessors (listResults, listView,
// reviewCode, fileSide, listSide) across 1-side and 2-side layouts
// (file|review, file|results, review|file, results|review, file|file,
// Keys over file/list), plus R84 hold and between-frame transitions.
func TestStep5aRoleSideAccessorsAttacks(t *testing.T) {
	t.Run("UnfocusedListAndFileSideLayouts", func(t *testing.T) {
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.open("b.go")
		s.open("a.go")
		s.settle()

		// file|review with keys on file (side 0): unfocused listSide is side 1 (review).
		wantKinds(t, w, "file|review")
		w.focusSide(s.h, paneLeft)
		s.frame()
		if w.fileSide() != paneLeft || w.listSide() != paneRight || w.listResults() != nil {
			t.Fatalf("file|review: fs=%v ls=%v res=%v", w.fileSide(), w.listSide(), w.listResults())
		}
		if w.resultsSide() != paneRight || w.openSide() != paneLeft {
			t.Fatalf("file|review: resultsSide=%v openSide=%v", w.resultsSide(), w.openSide())
		}
		if w.Multibuffer() != nil || w.MultibufferList() != nil || w.MultibufferCaret() != "none" {
			t.Fatalf("file|review: expected nil Multibuffer")
		}
		agree(t, w, "file|review keys on file")

		// file|results with keys on file (side 0): unfocused listSide is side 1 (results).
		s.searchFor("beta")
		s.settle()
		w.focusSide(s.h, paneLeft)
		s.frame()
		wantKinds(t, w, "file|results")
		if w.listSide() != paneRight || w.listResults() == nil || w.listView() == nil || w.reviewCode() != nil {
			t.Fatalf("file|results: ls=%v res=%v list=%v code=%v", w.listSide(), w.listResults() != nil, w.listView() != nil, w.reviewCode() != nil)
		}
		if w.Multibuffer() == nil || w.MultibufferList() == nil {
			t.Fatalf("file|results: Multibuffer nil while keys on file")
		}
		// Hover over file sends PointerGone to unfocused results list without panicking.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: w.fileRect().Min.X + 10, Y: w.fileRect().Min.Y + 10}})
		agree(t, w, "file|results keys on file")

		// results|review: keys on results -> listResults non-nil; keys on review -> listResults nil.
		s.key("cmd-alt-\\") // keys to results (side 1)
		s.key("ctrl-cmd-left")
		s.settle()
		wantKinds(t, w, "results|review")
		if w.listSide() != paneLeft || w.listResults() == nil || w.reviewCode() != nil {
			t.Fatalf("results|review (keys on results): ls=%v res=%v code=%v", w.listSide(), w.listResults() != nil, w.reviewCode() != nil)
		}
		agree(t, w, "results|review keys on results")

		w.focusSide(s.h, paneRight)
		s.frame()
		if w.listSide() != paneRight || w.listResults() != nil {
			t.Fatalf("results|review (keys on review): ls=%v res=%v", w.listSide(), w.listResults() != nil)
		}
		agree(t, w, "results|review keys on review")
	})

	t.Run("FileFileAndKeysAndHold", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.settle()
		// file|file: listSide == noSide, listResults == nil, listView == nil, reviewCode == nil.
		s.key("cmd-\\")
		s.settle()
		wantKinds(t, w, "file|file")
		if w.listSide() != noSide || w.listResults() != nil || w.listView() != nil || w.reviewCode() != nil {
			t.Fatalf("file|file: ls=%v res=%v list=%v code=%v", w.listSide(), w.listResults(), w.listView(), w.reviewCode())
		}
		if w.sideFor(w.cur) != w.kside {
			t.Fatalf("file|file: sideFor=%v want kside=%v", w.sideFor(w.cur), w.kside)
		}
		agree(t, w, "file|file")

		// Keys over file side: fileSide still finds the side, editorOf returns nil.
		w.openKeys(s.h)
		s.frame()
		if w.fileSide() != w.kside || w.editorOf(paneLeft) != nil {
			t.Fatalf("keys over file: fs=%v kside=%v editorOf=%v", w.fileSide(), w.kside, w.editorOf(paneLeft))
		}
		agree(t, w, "keys over file")

		// R84 hold: accessors still agree with role cache.
		w.holdOff(true)
		w.syncFocus(s.h)
		agree(t, w, "hold with keys over file")
	})
}

// Step 5b attacks: overSides dropdown side/view tracking & renumbering,
// showIn without w.fs across two file sides (pressTabs + nav), explicit
// keysOff R84 hold flag, and composer.backSide renumbering on side collapse.
func TestStep5bExplicitSideStateAttacks(t *testing.T) {
	t.Run("OverSidesDropdownRenumberAndClose", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.settle()
		// Move review to side 0, then move a.go to side 1 -> review|file.
		s.key("cmd-alt-R")
		s.key("ctrl-cmd-left")
		w.setFocus(s.h, paneLeft)
		s.key("ctrl-cmd-right")
		s.settle()
		wantKinds(t, w, "review|file")

		// Open crumbs dropdown on side 1's file.
		w.openDrop(s.h, w.cfg.Root)
		if !w.dropdown.open() || w.dropdown.side != paneRight || w.dropdown.ed != w.cur.ed {
			t.Fatalf("dropdown setup: open=%v side=%v ed=%v", w.dropdown.open(), w.dropdown.side, w.dropdown.ed)
		}
		// Close side 0 (review): side 1 collapses into side 0; dropdown renumbers and stays open.
		w.closeView(s.h, paneLeft, w.sides[paneLeft].cur)
		if !w.dropdown.open() || w.dropdown.side != paneLeft {
			t.Fatalf("after side 0 collapsed: dropdown open=%v side=%v want open on paneLeft", w.dropdown.open(), w.dropdown.side)
		}
		agree(t, w, "dropdown renumbered on side 0 collapse")

		// Split a.go into side 1 (cmd-\): file view changes -> overSides closes dropdown.
		s.key("cmd-\\")
		if w.dropdown.open() {
			t.Fatalf("overSides did not close dropdown when file view changed")
		}
		agree(t, w, "dropdown closed on view change")
	})

	t.Run("ShowInTwoFileSidesWithoutFS", func(t *testing.T) {
		r := tabsERig(t, 2000)
		w := r.w
		r.key("cmd-\\")
		r.frame()
		left := w.viewIn(w.tabs["a.go"], paneLeft)
		right := w.viewIn(w.tabs["a.go"], paneRight)
		if left == nil || right == nil || left.ed == right.ed {
			t.Fatal("setup: expected two views of a.go")
		}
		// Simulate tabs.go:634 / nav.go:518: set kside before showIn.
		w.focusSide(r.h, paneLeft)
		if w.cur.ed != left.ed {
			t.Fatalf("setup: cur.ed != left.ed")
		}
		w.kside = paneRight
		w.showIn(w.tabs["a.go"], paneRight)
		w.focusSide(r.h, paneRight)
		if w.cur.ed != right.ed {
			t.Fatalf("showIn to right view did not rebind cur.ed to right.ed")
		}
		agree(t, w, "showIn to right view")
	})

	t.Run("KeysOffHoldFlagAndComposerBackSide", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.settle()
		w.holdOff(true)
		if !w.keysOff || !w.isHeldOff() || w.keysRole() != paneNone || !w.held() || !w.keysHeld() {
			t.Fatalf("holdOff: keysOff=%v focus=%d held=%v", w.keysOff, w.keysRole(), w.held())
		}
		agree(t, w, "holdOff sets keysOff")

		w.unholdKeys(s.h)
		if w.keysOff || w.isHeldOff() || w.keysRole() != paneLeft || w.held() {
			t.Fatalf("unholdKeys: keysOff=%v focus=%d held=%v", w.keysOff, w.keysRole(), w.held())
		}
		agree(t, w, "unholdKeys clears keysOff")

		// Composer backSide renumbers when side 0 collapses.
		r := newR801(t)
		rw := r.w
		r.press(r.code, 1)
		r.frames()
		r.cmdK()
		r.frames()
		if rw.comp == nil || !rw.comp.backList || rw.comp.backSide != paneRight {
			t.Fatalf("composer setup: comp=%v backList=%v backSide=%v", rw.comp != nil, rw.comp.backList, rw.comp.backSide)
		}
		r.s.key("esc")
		r.frames()
		if rw.kside != paneRight || rw.keysRole() != paneRight {
			t.Fatalf("closeComposer: kside=%d focus=%d want 1/1", rw.kside, rw.keysRole())
		}
		agree(t, rw, "composer backSide return")

		// Stale backSide: list closes while composer stays open on a.go,
		// uncovering an unrelated file on backSide -> composerBackSide is
		// noSide, here() stays on a.go, and closeComposer stays on a.go.
		r.press(r.code, 1)
		r.frames()
		r.cmdK()
		r.frames()
		if rw.comp == nil || !rw.comp.backList || rw.comp.backSide != paneRight {
			t.Fatalf("composer setup 2: comp=%v backList=%v backSide=%v", rw.comp != nil, rw.comp.backList, rw.comp.backSide)
		}
		// Close the review tab on side 1 while keeping side 1 alive with a file.
		rw.closeView(r.s.h, paneRight, rw.sides[paneRight].cur)
		if rw.comp == nil {
			t.Fatalf("composer closed unexpectedly when review closed")
		}
		if got := rw.composerBackSide(); got != noSide {
			t.Fatalf("composerBackSide after review closed = %v, want noSide", got)
		}
		if p, ok := rw.here(); !ok || p.side != rw.kside {
			t.Fatalf("here() after review closed = (%v, %v), want side %v", p, ok, rw.kside)
		}
		r.s.key("esc")
		r.frames()
		if rw.kside != paneLeft {
			t.Fatalf("closeComposer after review closed moved kside to %v, want paneLeft", rw.kside)
		}
		agree(t, rw, "composer close after backSide list closed")
	})
}

// Phase 2a (roles-6) attacks: unified sideAt path for scroll, right-click menu,
// and pointer shape (including ruling (b): folded list heads on the unfocused
// side show CursorPointer).
func TestStep6ScrollMenuPointerShape(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}

	t.Run("ScrollBothSidesAndCapturePrecedence", func(t *testing.T) {
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.open("b.go")
		s.open("a.go")
		s.settle()

		// file|file (same file split via cmd-\): scroll hits both sides cleanly.
		s.key("cmd-\\")
		s.frame()
		wantKinds(t, w, "file|file")
		for _, p := range []paneID{paneLeft, paneRight} {
			pt := mid(w.lay.body[p])
			if got, _ := w.sideAt(pt); got != p {
				t.Fatalf("sideAt(%v) = %v, want %v", pt, got, p)
			}
			w.Event(s.h, port.ScrollEvent{Pos: pt, Delta: port.Point{Y: 24}})
			agree(t, w, fmt.Sprintf("scroll file|file side %d", p))
		}

		// Keys tab in unfocused side scrolls its own keys.scroll.
		w.focusSide(s.h, paneRight)
		w.openKeys(s.h)
		s.frame()
		w.focusSide(s.h, paneLeft)
		s.frame()
		kp := w.sides[paneRight].cur.keys
		before := kp.scroll
		w.Event(s.h, port.ScrollEvent{Pos: mid(w.lay.body[paneRight]), Delta: port.Point{Y: 40}})
		if kp.scroll != before+40 {
			t.Fatalf("unfocused Keys tab scroll=%v, want %v", kp.scroll, before+40)
		}

		// Capture precedence: while dragging in paneLeft, wheel over paneRight
		// scrolls paneLeft (not paneRight's Keys tab).
		before = kp.scroll
		w.capture = paneLeft
		w.Event(s.h, port.ScrollEvent{Pos: mid(w.lay.body[paneRight]), Delta: port.Point{Y: 40}})
		w.capture = paneNone
		if kp.scroll != before {
			t.Fatalf("capture precedence broken: Keys tab scrolled to %v", kp.scroll)
		}
		agree(t, w, "scroll capture precedence")
	})

	t.Run("RightClickMenuBothSides", func(t *testing.T) {
		r := tabsERig(t, 2000)
		w := r.w
		r.key("cmd-\\")
		r.frame()
		wantKinds(t, w, "file|file")

		// Right-click on unfocused file side (side 0 while keys on side 1) focuses it and opens menu.
		w.focusSide(r.h, paneRight)
		r.frame()
		pt := port.Point{X: w.lay.body[paneLeft].Min.X + 80, Y: w.lay.body[paneLeft].Min.Y + 10}
		w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Pos: pt})
		if !w.dropdown.open() || !w.dropdown.menu || w.kside != paneLeft {
			t.Fatalf("right-click unfocused file: open=%v menu=%v kside=%d", w.dropdown.open(), w.dropdown != nil && w.dropdown.menu, w.kside)
		}
		w.closeDrop(r.h)
		agree(t, w, "right-click unfocused file")

		// Right-click on Keys tab does not open menu.
		w.openKeys(r.h)
		r.frame()
		w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Pos: mid(w.lay.body[paneLeft])})
		if w.dropdown.open() {
			t.Fatalf("right-click on Keys tab opened menu")
		}
		agree(t, w, "right-click Keys tab")
	})

	t.Run("PointerShapeAndRulingBUnfocusedFoldedHead", func(t *testing.T) {
		// results|review: fold a results head, move keys to review, verify
		// hovering the unfocused results' folded head shows CursorPointer (ruling (b)).
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.open("b.go")
		s.open("a.go")
		s.searchFor("beta")
		s.key("ctrl-cmd-left")
		s.settle()
		wantKinds(t, w, "results|review")

		// Fold the first results excerpt while keys are on results (side 0).
		w.focusSide(s.h, paneLeft)
		s.frame()
		if !w.Run(s.h, CmdFoldCloseAll) {
			t.Fatalf("setup: CmdFoldCloseAll did not run on results")
		}
		s.frame()
		headPt, ok := w.MultibufferHeadPoint(1)
		if !ok {
			// Fall back to top of results body if head is folded (no TextWindow item).
			headPt = port.Point{X: w.lay.body[paneLeft].Min.X + 60, Y: w.lay.body[paneLeft].Min.Y + 8}
		}
		// Move keys to review (side 1) so results (side 0) is the unfocused list side.
		w.focusSide(s.h, paneRight)
		s.frame()
		if w.listSide() != paneRight {
			t.Fatalf("setup: listSide=%v want paneRight", w.listSide())
		}
		if got := w.shapeAt(headPt); got != port.CursorPointer {
			t.Fatalf("ruling (b): unfocused folded results head shape=%v, want CursorPointer", got)
		}

		// Input slot text field shows CursorText (beam); divider shows CursorDefault.
		w.Run(s.h, CmdQuickOpen)
		s.frame()
		if got := w.shapeAt(mid(w.lay.inputText)); got != port.CursorText {
			t.Fatalf("inputText shape=%v, want CursorText", got)
		}
		s.key("esc")
		s.frame()
		if got := w.shapeAt(mid(w.lay.divider)); got != port.CursorDefault {
			t.Fatalf("divider shape=%v, want CursorDefault", got)
		}
		agree(t, w, "pointer shape ruling (b)")
	})

	t.Run("BetweenFrameSide0CollapseShiftsLayoutRects", func(t *testing.T) {
		r := tabsERig(t, 2000)
		w := r.w
		r.key("cmd-\\")
		r.frame()
		wantKinds(t, w, "file|file")
		oldLeftBody := w.lay.body[paneLeft]
		oldRightBody := w.lay.body[paneRight]
		oldRightHead := w.lay.head[paneRight]
		oldRightStrip := w.lay.strips[paneRight].tabs

		// Close side 0's only tab between frames (no Paint yet).
		w.closeView(r.h, paneLeft, w.sides[paneLeft].cur)
		if w.twoSides() {
			t.Fatal("setup: expected single side after closing side 0")
		}
		if w.lay.body[paneLeft] != oldRightBody || w.lay.body[paneRight] != (port.Rect{}) {
			t.Fatalf("body rects not shifted on collapse: left=%v right=%v want left=%v right=zero", w.lay.body[paneLeft], w.lay.body[paneRight], oldRightBody)
		}
		if w.lay.head[paneLeft] != oldRightHead || w.lay.head[paneRight] != (port.Rect{}) {
			t.Fatalf("head rects not shifted on collapse: left=%v right=%v want left=%v right=zero", w.lay.head[paneLeft], w.lay.head[paneRight], oldRightHead)
		}
		if w.lay.strips[paneLeft].tabs != oldRightStrip || w.lay.strips[paneRight].tabs != (port.Rect{}) {
			t.Fatalf("strip rects not shifted on collapse: left=%v right=%v want left=%v right=zero", w.lay.strips[paneLeft].tabs, w.lay.strips[paneRight].tabs, oldRightStrip)
		}
		// Point in old left body is dead; point in old right body hits surviving side 0.
		if p, _ := w.sideAt(mid(oldLeftBody)); p != noSide {
			t.Fatalf("sideAt(oldLeftBody) = %v, want noSide", p)
		}
		if p, _ := w.sideAt(mid(oldRightBody)); p != paneLeft {
			t.Fatalf("sideAt(oldRightBody) = %v, want paneLeft", p)
		}
		if got := w.shapeAt(mid(oldLeftBody)); got != port.CursorDefault {
			t.Fatalf("shapeAt(oldLeftBody) = %v, want CursorDefault", got)
		}
		if got := w.shapeAt(mid(oldRightBody)); got != port.CursorText {
			t.Fatalf("shapeAt(oldRightBody) = %v, want CursorText", got)
		}
		agree(t, w, "between-frame side 0 collapse")
	})
}

// Phase 2b (roles-7) attacks: unified side-based scrollbar press, hover,
// pointer press (including D13 unfocused review header OffText/Refused), and
// physical-side w.capture with side-0 collapse renumbering.
func TestStep7PressHoverLaneCapture(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}

	t.Run("ScrollbarPressOnUnfocusedSideKeepsSlotAndBox", func(t *testing.T) {
		// Make a long file so both views have a scrollbar lane.
		var sb strings.Builder
		for i := 0; i < 200; i++ {
			fmt.Fprintf(&sb, "line %d alpha beta\n", i+1)
		}
		w, s, _ := newSearchIn(t, map[string]string{"a.go": sb.String(), "b.go": "beta\n"})
		s.key("cmd-\\")
		s.frame()
		wantKinds(t, w, "file|file")

		// Open Find slot on side 0; press scrollbar lane on unfocused side 1 -> slot stays open!
		w.focusSide(s.h, paneLeft)
		w.Run(s.h, CmdFind)
		s.frame()
		if w.inp == nil {
			t.Fatal("setup: find slot not open")
		}
		lanePt := port.Point{X: w.lay.body[paneRight].Max.X - 4, Y: mid(w.lay.body[paneRight]).Y}
		if q, _, ok := w.scrollZoneAt(lanePt); !ok || q != paneRight {
			t.Fatalf("setup: scrollZoneAt(%v) = (%v, %v), want (paneRight, true)", lanePt, q, ok)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: lanePt})
		if w.inp == nil {
			t.Fatalf("ruling (b): scrollbar press on unfocused file side closed find slot")
		}
		if w.capture != paneRight {
			t.Fatalf("scrollbar press capture=%v, want paneRight", w.capture)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: lanePt})
		s.key("esc")
		s.frame()

		// Open comment box on side 0; press scrollbar lane on unfocused side 1 -> comment box stays open!
		w.Run(s.h, CmdComment)
		s.frame()
		if w.comp == nil {
			t.Fatal("setup: comment box not open")
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: lanePt})
		if w.comp == nil {
			t.Fatalf("ruling (b): scrollbar press on unfocused file side parked comment box")
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: lanePt})
		s.key("esc")
		s.frame()
		agree(t, w, "scrollbar press on unfocused side")
	})

	t.Run("D13UnfocusedReviewHeaderMarksOffTextRefused", func(t *testing.T) {
		r := newR801(t)
		w := r.w
		// Open a multibuffer via OpenMultibuffer, then move it to side 0 -> results|review.
		if err := w.OpenMultibuffer(r.s.h, []string{"a.txt:1-3"}); err != nil {
			t.Fatalf("OpenMultibuffer: %v", err)
		}
		r.frames()
		if w.sides[paneRight].cur != nil && w.sides[paneRight].cur.kind == kindResults {
			w.focusSide(r.s.h, paneRight)
			w.moveTab(r.s.h, paneLeft)
			r.frames()
		}
		wantKinds(t, w, "results|review")
		// Ensure review list starts with OffText=false, Refused=false, and keys are on results (side 0).
		l := w.listOf(paneRight)
		if l == nil {
			t.Fatal("setup: no review code list")
		}
		l.OffText, l.Refused = false, false
		w.focusSide(r.s.h, paneLeft)
		r.frames()

		// Press the unfocused review's header (side 1): D13 fix marks OffText and Refused.
		w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: mid(w.lay.head[paneRight])})
		if !l.OffText || !l.Refused {
			t.Fatalf("D13: pressing unfocused review header left OffText=%v Refused=%v, want true/true", l.OffText, l.Refused)
		}
		agree(t, w, "D13 unfocused review header press")
	})

	t.Run("CaptureRenumberedOnSide0Collapse", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.key("cmd-\\")
		s.frame()
		wantKinds(t, w, "file|file")
		// Start a press in side 1 -> capture == paneRight.
		pt := port.Point{X: w.lay.body[paneRight].Min.X + 80, Y: w.lay.body[paneRight].Min.Y + 10}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt})
		if w.capture != paneRight {
			t.Fatalf("press on side 1: capture=%v want paneRight", w.capture)
		}
		// Collapse side 0 mid-drag -> side 1 renumbers to side 0, capture renumbers to paneLeft!
		w.dropTab(paneLeft, w.sides[paneLeft].cur)
		if w.capture != paneLeft {
			t.Fatalf("after side 0 collapse: capture=%v want paneLeft", w.capture)
		}
		agree(t, w, "capture renumbered on side 0 collapse")
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
		if w.capture != paneNone {
			t.Fatalf("after release: capture=%v want paneNone", w.capture)
		}
		agree(t, w, "capture released")
	})

	t.Run("HoverUnfocusedFileSide", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.key("cmd-\\")
		s.frame()
		w.focusSide(s.h, paneLeft)
		s.frame()
		// Hover over unfocused side 1's body does not panic and keeps checkSides green.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: mid(w.lay.body[paneRight])})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: mid(w.lay.body[paneLeft])})
		agree(t, w, "hover both file sides")
	})

	t.Run("BetweenFrameSide0CollapsePressHoverHead", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.key("cmd-\\")
		s.frame()
		wantKinds(t, w, "file|file")
		oldLeftBody := w.lay.body[paneLeft]
		oldLeftHead := w.lay.head[paneLeft]
		oldRightHead := w.lay.head[paneRight]
		oldRightBody := w.lay.body[paneRight]

		// Collapse side 0 between frames (no Paint yet).
		w.closeView(s.h, paneLeft, w.sides[paneLeft].cur)
		if p := w.headAt(mid(oldLeftHead)); p != noSide {
			t.Fatalf("headAt(oldLeftHead) = %v, want noSide", p)
		}
		if p := w.headAt(mid(oldRightHead)); p != paneLeft {
			t.Fatalf("headAt(oldRightHead) = %v, want paneLeft", p)
		}
		// Primary press on dead oldLeftBody does not capture or panic.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: mid(oldLeftBody)})
		if w.capture != paneNone {
			t.Fatalf("press on dead oldLeftBody captured %v, want paneNone", w.capture)
		}
		// Primary press on surviving oldRightBody captures paneLeft.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: mid(oldRightBody)})
		if w.capture != paneLeft {
			t.Fatalf("press on surviving oldRightBody captured %v, want paneLeft", w.capture)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: mid(oldRightBody)})
		agree(t, w, "between-frame side 0 collapse press/hover/head")
	})
}

// Phase 2c (roles-8) attacks: unified side-based paintHeaders (ruling (b) full
// headers on repeating-kind layouts, per-side crumb/help hit-testing & collapse
// shifting, R74 refusal non-duplication) and retiring keysReadAsReview.
func TestStep8HeadersAndKeysInList(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}

	t.Run("FileFileBothSidesFullHeadersAndHitTest", func(t *testing.T) {
		w, s, _ := newSearchIn(t, map[string]string{
			"a.go": "package p\n\nfunc Alpha() {}\n",
			"b.go": "package p\n\nfunc Beta() {}\n",
		})
		// Open b.go and move it to side 1 -> file|file (a.go | b.go).
		w.Open(s.h, "b.go", nil)
		s.settle()
		s.key("ctrl-cmd-right")
		s.settle()
		wantKinds(t, w, "file|file")

		// Put carets inside each file's func so both have a Decl crumb.
		w.sides[paneLeft].cur.ed.SelectRange(paneHost{s.h}, len("package p\n\nfunc "), len("package p\n\nfunc "))
		w.sides[paneRight].cur.ed.SelectRange(paneHost{s.h}, len("package p\n\nfunc "), len("package p\n\nfunc "))
		w.focusSide(s.h, paneLeft)
		s.frame()
		s.frame()

		// Both sides painted full file headers: crumbs, decl crumb, and "?" help rect.
		for _, p := range []paneID{paneLeft, paneRight} {
			if len(w.lay.fileHeads[p].Crumbs) == 0 || len(w.lay.sideDirs[p]) == 0 {
				t.Fatalf("side %d: missing crumbs (crumbs=%v dirs=%v)", p, w.lay.fileHeads[p].Crumbs, w.lay.sideDirs[p])
			}
			if w.lay.helpRects[p].Dx() <= 0 || !w.onHelp(mid(w.lay.helpRects[p])) {
				t.Fatalf("side %d: missing help '?' rect (%v)", p, w.lay.helpRects[p])
			}
		}
		if len(w.lay.helps) != 2 {
			t.Fatalf("file|file: expected 2 help rects, got %d (%v)", len(w.lay.helps), w.lay.helps)
		}

		// Focus colour: focused side's header name in th.Text, unfocused side's in th.Secondary.
		focName := w.sides[paneLeft].cur.file.path
		unfocName := w.sides[paneRight].cur.file.path
		type posRun struct {
			text string
			pos  port.Point
			col  port.Color
		}
		var runs []posRun
		pc := &posInkCanvas{on: func(t string, pos port.Point, col port.Color) {
			runs = append(runs, posRun{t, pos, col})
		}}
		w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, pc, testShaper{W: 8})
		foundFoc, foundUnfoc := false, false
		for _, run := range runs {
			if run.text == focName && in(w.lay.head[paneLeft], run.pos) {
				foundFoc = true
				if run.col != w.th.Text {
					t.Fatalf("focused file header %q col=%08x, want th.Text=%08x", focName, uint32(run.col), uint32(w.th.Text))
				}
			}
			if run.text == unfocName && in(w.lay.head[paneRight], run.pos) {
				foundUnfoc = true
				if run.col != w.th.Secondary {
					t.Fatalf("unfocused file header %q col=%08x, want th.Secondary=%08x", unfocName, uint32(run.col), uint32(w.th.Secondary))
				}
			}
		}
		if !foundFoc || !foundUnfoc {
			t.Fatalf("missing header names in frame: %q=%v %q=%v", focName, foundFoc, unfocName, foundUnfoc)
		}

		// Hover and click a crumb on the UNFOCUSED file side (paneRight).
		c0 := w.lay.fileHeads[paneRight].Crumbs[0]
		crumbPt := port.Point{
			X: w.lay.head[paneRight].Min.X + c0.X + c0.W/2,
			Y: mid(w.lay.head[paneRight]).Y,
		}
		if got := w.shapeAt(crumbPt); got != port.CursorPointer {
			t.Fatalf("unfocused file crumb shape=%v, want CursorPointer", got)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: crumbPt})
		if !w.dropdown.open() || w.kside != paneRight {
			t.Fatalf("click crumb on unfocused file side: dropdown open=%v kside=%v", w.dropdown.open(), w.kside)
		}
		w.closeDrop(s.h)
		w.focusSide(s.h, paneLeft)
		s.frame()

		// Click "?" on the unfocused file side (paneRight) opens Keys tab on paneRight.
		helpRight := mid(w.lay.helpRects[paneRight])
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: helpRight})
		if !w.focusIs(kindKeys) || w.kside != paneRight {
			t.Fatalf("click '?' on unfocused file side: kindKeys=%v kside=%v", w.focusIs(kindKeys), w.kside)
		}
		s.key("esc") // close Keys tab -> back to file|file
		s.frame()
		wantKinds(t, w, "file|file")

		// Between-frame side-0 collapse shifts fileHeads/sideDirs/helpRects and rebuilds helps.
		oldLeftHelp := w.lay.helpRects[paneLeft]
		oldRightHelp := w.lay.helpRects[paneRight]
		oldLeftCrumbPt := port.Point{
			X: w.lay.head[paneLeft].Min.X + w.lay.fileHeads[paneLeft].Crumbs[0].X + 2,
			Y: mid(w.lay.head[paneLeft]).Y,
		}
		w.closeView(s.h, paneLeft, w.sides[paneLeft].cur)
		if w.onHelp(mid(oldLeftHelp)) {
			t.Fatalf("onHelp still true on dead old side-0 help rect after collapse")
		}
		if !w.onHelp(mid(oldRightHelp)) {
			t.Fatalf("onHelp false on surviving side's help rect after collapse")
		}
		if got := w.crumbAt(oldLeftCrumbPt); got != "" {
			t.Fatalf("crumbAt on dead old side-0 header = %q, want empty", got)
		}
		agree(t, w, "file|file headers and collapse")
	})

	t.Run("ResultsReviewAndResultsResultsFullListHeaders", func(t *testing.T) {
		w, s, f := newSearch(t)
		searchHits(w, s, f, "beta")
		s.open("b.go")
		s.open("a.go")
		s.searchFor("beta")
		s.key("ctrl-cmd-left")
		s.settle()
		wantKinds(t, w, "results|review")

		// Keys on results (side 0): unfocused review (side 1) still has "?" and coverage.
		w.focusSide(s.h, paneLeft)
		s.frame()
		if len(w.lay.helps) != 2 || w.lay.helpRects[paneRight].Dx() <= 0 {
			t.Fatalf("results|review: expected 2 help rects, got %v", w.lay.helps)
		}
		var ic inkCanvas
		ic.frame(s)
		sawReviewTitle := false
		for _, run := range ic.runs {
			if strings.HasPrefix(run.text, "Review") {
				sawReviewTitle = true
				if run.col != w.th.Secondary {
					t.Fatalf("unfocused review header %q col=%08x, want Secondary=%08x", run.text, uint32(run.col), uint32(w.th.Secondary))
				}
			}
		}
		if !sawReviewTitle {
			t.Fatalf("unfocused review header title not painted")
		}

		// Keys on review (side 1): unfocused results (side 0) paints its own mbTitleOf.
		w.focusSide(s.h, paneRight)
		s.frame()
		wantTitle := w.mbTitleOf(w.sides[paneLeft].cur.res)
		ic = inkCanvas{}
		ic.frame(s)
		sawMbTitle := false
		for _, run := range ic.runs {
			if run.text == wantTitle {
				sawMbTitle = true
			}
		}
		if !sawMbTitle {
			t.Fatalf("unfocused results header did not paint mbTitle %q", wantTitle)
		}
		agree(t, w, "results|review full list headers")
	})

	t.Run("KeysTabInListSideReadsAsKindKeys", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.settle()
		s.key("cmd-alt-R")
		s.settle()
		wantKinds(t, w, "file|review")

		// Move keys to review, set a review aim, then open Keys tab in review side.
		w.focusSide(s.h, paneRight)
		s.frame()
		w.Event(s.h, port.FocusEvent{Focused: true})
		w.openKeys(s.h)
		s.frame()
		if !w.focusIs(kindKeys) || w.focusIs(kindReview) {
			t.Fatalf("Keys in list side: kindKeys=%v kindReview=%v", w.focusIs(kindKeys), w.focusIs(kindReview))
		}
		if w.Focus() != "keys" || w.CaretIn() != "keys" {
			t.Fatalf("Keys in list side: Focus=%q CaretIn=%q, want keys/keys", w.Focus(), w.CaretIn())
		}
		// Review-only commands are refused by the Keys tab (keysRefuse), not executed as review.
		for _, cmd := range []string{CmdMarkReviewed, CmdItemToFile} {
			w.Run(s.h, cmd)
			if !strings.Contains(strings.ToLower(w.Message()), "keys") && !strings.Contains(strings.ToLower(w.Message()), "close") {
				t.Fatalf("review command %s on Keys tab in list side: unexpected msg %q", cmd, w.Message())
			}
		}
		// Typing filters Keys tab, does not edit file.
		before := w.cur.doc.Buf.Snapshot().Text().String()
		s.typeText("find")
		if w.cur.doc.Buf.Snapshot().Text().String() != before {
			t.Fatalf("typing on Keys tab in list side edited file")
		}
		if k := w.focusedKeys(); k == nil || k.filter != "find" {
			t.Fatalf("typing on Keys tab did not filter: %v", k)
		}
		// First esc clears filter; second esc closes Keys tab back to review (does not jump to paneLeft).
		s.key("esc")
		if k := w.focusedKeys(); k == nil || k.filter != "" {
			t.Fatalf("first esc did not clear Keys filter")
		}
		s.key("esc")
		s.frame()
		if !w.focusIs(kindReview) || w.kside != paneRight {
			t.Fatalf("second esc from Keys in list side: kindReview=%v kside=%v, want true/paneRight", w.focusIs(kindReview), w.kside)
		}
		agree(t, w, "Keys tab in list side")
	})

	t.Run("R74RefusalNotDuplicatedAcrossTwoFileSides", func(t *testing.T) {
		w, s, _ := newSearchIn(t, map[string]string{
			"a.go": "package p\n\nfunc A() {}\n",
			"b.go": "package p\n\nfunc B() {}\n",
		})
		w.Open(s.h, "b.go", nil)
		s.settle()
		s.key("ctrl-cmd-right")
		s.settle()
		wantKinds(t, w, "file|file")

		w.say("%s: 1 file outside the workspace", notShownHead)
		var ic inkCanvas
		ic.frame(s)
		hits := 0
		for _, run := range ic.runs {
			if strings.Contains(run.text, notShownHead) {
				hits++
			}
		}
		if hits != 1 {
			t.Fatalf("R74 refusal painted %d times across file|file, want exactly 1", hits)
		}
		agree(t, w, "R74 refusal single-sided in file|file")
	})
}

type posInkCanvas struct {
	testCanvas
	on func(text string, pos port.Point, col port.Color)
}

func (c *posInkCanvas) Glyphs(l *port.ShapedLine, from, to int, at port.Point, col port.Color) {
	if from >= 0 && to <= len(l.Text) && from < to {
		c.on(l.Text[from:to], at, col)
	}
}
