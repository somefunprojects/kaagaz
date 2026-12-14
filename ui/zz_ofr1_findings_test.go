package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// ofrPointInText finds a window point inside the first painted review text
// item showing needle without moving focus to that item.
func ofrPointInText(t *testing.T, w *Workspace, needle string) port.Point {
	t.Helper()
	l := w.ReviewList()
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	for _, pi := range l.PaintedItems() {
		ed := l.EditorOf(pi.ID)
		if pi.Head || ed == nil {
			continue
		}
		vt, ok := l.TextOrigin(pi.ID)
		if !ok {
			continue
		}
		_, lines := ed.PaintedRows()
		tv := ed.TextView()
		for _, pl := range lines {
			a := tv.Text.LineStart(pl.Line)
			line := tv.Text.Slice(a, tv.Text.LineEnd(pl.Line)).String()
			if !strings.Contains(line, needle) || pl.R0 != 0 {
				continue
			}
			for x := float32(60); x < body.Dx()-10; x += 12 {
				local := port.Point{X: x, Y: pl.Y + pl.RowH/2}
				if _, inGutter := ed.GutterAt(local); inGutter {
					continue
				}
				if _, ok := ed.OffsetAt(local); ok {
					return port.Point{X: body.Min.X + x, Y: body.Min.Y + vt + pl.Y + pl.RowH/2}
				}
			}
		}
	}
	t.Fatalf("premise: painted review text does not show %q", needle)
	return port.Point{}
}

// BIG: ui/mbview.go:239 (w.carry), ui/sides.go:162-164 (carry moves w.kside
// when carrying out of the focused side), ui/mbview.go:282-284 (oldQuiet
// returns without restoring focus or calling syncFocus).
//
// When an existing "old: PATH" tab shares a side with the review (because the
// person moved the review tab to the left side while following was on, or
// opened an old tab and moved it to the review's side), following carries the
// old tab to the other side and steals w.kside along with it. The keys leave
// the review (Focus becomes "results" while CaretIn stays "review"), breaking
// typing and stopping following until the person clicks back into the review.
func TestZZOfr1CarryStealsKeys(t *testing.T) {
	t.Run("reviewMovedToOldSide", func(t *testing.T) {
		r := newOldRig(t)
		w, s := r.w, r.s
		big2500, big101 := r.item("big.txt", 2500), r.item("big.txt", 101)

		r.keysOn(big2500)
		if !w.Run(s.h, CmdOldFollow) {
			t.Fatal("CmdOldFollow was not taken")
		}
		r.frames()
		r.frames()
		if p := r.only(); p.title != "old: big.txt" {
			t.Fatalf("premise: old tab %q", p.title)
		}
		// Move the review tab to paneLeft so Review and old: big.txt share paneLeft.
		w.toReview(s.h)
		w.moveTab(s.h, paneLeft)
		r.frames()
		if w.whereIs(w.reviewTab()) != paneLeft || !w.focusIs(kindReview) {
			t.Fatalf("premise: review at %v focusIs=%v", w.whereIs(w.reviewTab()), w.focusIs(kindReview))
		}
		// Move to another item of big.txt in the review.
		l, snap := w.ReviewList(), w.ReviewComposite()
		l.FocusItem(paneHost{s.h}, snap.Texts(big101.Content)[0])
		r.frames()
		r.frames()
		if !w.focusIs(kindReview) || w.Focus() != "review" || w.kside != w.whereIs(w.reviewTab()) {
			t.Fatalf("following stole keys: kside=%v reviewSide=%v focusIs=%v Focus=%q CaretIn=%q",
				w.kside, w.whereIs(w.reviewTab()), w.focusIs(kindReview), w.Focus(), w.CaretIn())
		}
	})

	t.Run("oldMovedToReviewSide", func(t *testing.T) {
		r := newOldRig(t)
		w, s := r.w, r.s
		big2500 := r.item("big.txt", 2500)

		// Person opens old: big.txt, moves it into the review's side, and returns to the review.
		r.keysOn(big2500)
		if !w.Run(s.h, CmdOpenOld) {
			t.Fatal("CmdOpenOld was not taken")
		}
		r.frames()
		w.moveTab(s.h, paneRight)
		r.frames()
		w.toReview(s.h)
		r.frames()
		if !w.focusIs(kindReview) || w.whereIs(w.resultsTab(r.only())) != w.whereIs(w.reviewTab()) {
			t.Fatalf("premise: review at %v old at %v focus=%q",
				w.whereIs(w.reviewTab()), w.whereIs(w.resultsTab(r.only())), w.Focus())
		}
		w.Run(s.h, CmdOldFollow)
		r.frames()
		r.frames()
		if !w.focusIs(kindReview) || w.Focus() != "review" || w.kside != w.whereIs(w.reviewTab()) {
			t.Fatalf("following stole keys: kside=%v reviewSide=%v focusIs=%v Focus=%q CaretIn=%q",
				w.kside, w.whereIs(w.reviewTab()), w.focusIs(kindReview), w.Focus(), w.CaretIn())
		}
	})
}

// BIG: ui/oldversion.go:230 (oldFollowStep runs while w.dropdown.isMenu() is
// true), ui/mbview.go:275 (w.setCur), ui/tabs.go:407 (w.closeDrop).
//
// While "Old Version Follows Review" is on, right-clicking another file's code
// in the review focuses that excerpt and opens the context menu in menuPress,
// then schedules a frame. On that frame oldFollowStep runs before paintDrop,
// switches the other side's current tab via setCur, and setCur calls closeDrop,
// dismissing the context menu before it is ever painted. The person has to
// right-click twice on every other file in the review.
func TestZZOfr1RightClickOtherFileKillsMenu(t *testing.T) {
	r := newOldRig(t)
	w, s := r.w, r.s
	big2500, multi := r.item("big.txt", 2500), r.item("multi.txt", -1)

	l, snap := w.ReviewList(), w.ReviewComposite()
	mids := snap.Texts(multi.Content)
	if len(mids) == 0 {
		t.Fatal("premise: multi.txt has no text row")
	}

	// Premise with follow off: right-clicking multi.txt opens the context menu.
	r.keysOn(big2500)
	l.ScrollToItem(mids[0])
	r.frames()
	pt := ofrPointInText(t, w, "multi 0")
	meRclick(s, pt, 0)
	if !w.dropdown.isMenu() {
		t.Fatal("premise: right-click menu did not open with follow off")
	}
	w.closeDrop(s.h)
	r.frames()

	// Turn follow on while on big.txt, then scroll to multi.txt and right-click it.
	r.keysOn(big2500)
	if !w.Run(s.h, CmdOldFollow) {
		t.Fatal("CmdOldFollow was not taken")
	}
	r.frames()
	r.frames()
	if p := r.only(); p.title != "old: big.txt" {
		t.Fatalf("premise: old tab %q", p.title)
	}
	l.ScrollToItem(mids[0])
	r.frames()
	if w.targetItem() != big2500 {
		t.Fatal("premise: target moved away from big.txt before right-click")
	}
	pt = ofrPointInText(t, w, "multi 0")
	meRclick(s, pt, 0)
	if !w.dropdown.isMenu() {
		t.Fatalf("right-click menu on another file vanished on its first frame while follow is on (old tab became %q)", r.only().title)
	}
}

// Restated under the front's ruling (2026-12-14): while one pane shows
// (LayoutFile or a narrow window), "Old Version Follows Review" stands down,
// says "Old version follows review: on (needs two panes)" when turned on,
// opens no old-version tab and touches nothing of the person's; once two
// panes show again, following catches up to the item the keys are on with its
// place in view.
func TestZZOfr1OnePaneStandsDownAndSaysSo(t *testing.T) {
	r := newOldRig(t)
	w, s := r.w, r.s
	w.cfg.Layout = LayoutFile
	r.frames()

	big2500 := r.item("big.txt", 2500)
	r.keysOn(big2500)
	leftCur := w.sides[paneLeft].cur
	if !w.Run(s.h, CmdOldFollow) {
		t.Fatal("CmdOldFollow was not taken")
	}
	if got, want := w.Message(), "Old version follows review: on (needs two panes)"; got != want {
		t.Errorf("strip %q, want %q", got, want)
	}
	r.frames()
	r.frames()
	if len(r.olds()) != 0 {
		t.Fatalf("one pane: opened %d old-version tab(s), want 0", len(r.olds()))
	}
	if w.sides[paneLeft].cur != leftCur || !w.focusIs(kindReview) || w.targetItem() != big2500 {
		t.Fatalf("one pane: touched person's pane or keys (leftCur=%v, focusIsReview=%v, target=%v)",
			w.sides[paneLeft].cur == leftCur, w.focusIs(kindReview), w.targetItem() == big2500)
	}

	// Returning to two panes catches up to the item the keys are on at its place.
	w.cfg.Layout = LayoutSplit
	r.frames()
	r.frames()
	p := r.only()
	if p.title != "old: big.txt" {
		t.Fatalf("after widening to two panes: old tab %q, want old: big.txt", p.title)
	}
	if !w.focusIs(kindReview) {
		t.Errorf("after catch-up: focus left the review (%q)", w.Focus())
	}
	if got := r.caretLine(p); got != 2500 {
		t.Errorf("after catch-up: old tab caret at line %d, want 2500", got)
	}
	if dump := strings.Join(p.list.Dump(), "\n"); !strings.Contains(dump, "line 2500") {
		t.Errorf("after catch-up: line 2500 not in view:\n%s", dump)
	}
}

// SMALL: ui/oldversion.go:49 (openOld clears w.rv.oldTab = nil before
// openOldOf checks oldWhy or opens a tab).
//
// When following has opened a tab for one file (big.txt) and the keys move to
// an item with no old version (an added file), invoking Open Old Version there
// is refused and opens nothing, yet openOld already cleared rv.oldTab. Moving
// on to another file (multi.txt) then leaves the step-opened old: big.txt tab
// open forever instead of closing it.
func TestZZOfr1RefusedOpenOldLeaksFollowedTab(t *testing.T) {
	r := newOldRig(t)
	w, s := r.w, r.s
	big2500, multi := r.item("big.txt", 2500), r.item("multi.txt", -1)
	var fresh *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "new.txt" && it.OldPath == "" && len(w.ReviewComposite().Texts(it.Content)) > 0 {
			fresh = it
		}
	}
	if fresh == nil {
		t.Fatal("premise: no item of new.txt shows text")
	}
	r.keysOn(big2500)
	w.Run(s.h, CmdOldFollow)
	r.frames()
	r.frames()
	if p := r.only(); p.title != "old: big.txt" {
		t.Fatalf("premise: %q", p.title)
	}
	r.keysOn(fresh)
	if p := r.only(); p.title != "old: big.txt" {
		t.Fatalf("premise on added file: %q", p.title)
	}
	w.Run(s.h, CmdOpenOld) // refused: "No old version: added file"
	r.frames()
	if got := w.Message(); got != "No old version: added file" {
		t.Fatalf("premise refusal: %q", got)
	}
	r.keysOn(multi)
	if len(r.olds()) != 1 || r.olds()[0].title != "old: multi.txt" {
		var titles []string
		for _, p := range r.olds() {
			titles = append(titles, p.title)
		}
		t.Fatalf("after refused CmdOpenOld on added file, moving to multi.txt left tabs %v, want only [old: multi.txt]", titles)
	}
}

// SMALL: ui/oldversion.go:230 (oldFollowStep checks w.focusIs(kindReview)
// without checking w.modal == nil).
//
// While a close modal holds the window, the review does not have the keys, yet
// oldFollowStep still runs if the targeted item changed just before MayClose
// (or during a reload behind the modal), opening/dropping tabs behind the modal.
func TestZZOfr1RunsBehindCloseModal(t *testing.T) {
	r := newOldRig(t)
	w, s := r.w, r.s
	big2500, multi := r.item("big.txt", 2500), r.item("multi.txt", -1)

	w.focusSide(s.h, paneLeft)
	r.frames()
	s.driver().Type("dirty")
	r.frames()

	r.keysOn(big2500)
	w.Run(s.h, CmdOldFollow)
	r.frames()
	r.frames()
	if p := r.only(); p.title != "old: big.txt" {
		t.Fatalf("premise: %q", p.title)
	}
	l, snap := w.ReviewList(), w.ReviewComposite()
	l.FocusItem(paneHost{s.h}, snap.Texts(multi.Content)[0])
	w.MayClose()
	if w.modal == nil {
		t.Fatal("premise: close modal did not open")
	}
	r.frames()
	r.frames()
	if p := r.only(); p.title != "old: big.txt" {
		t.Fatalf("oldFollowStep ran behind the close modal and switched old tab to %q", p.title)
	}
}

// SMALL: ui/oldversion.go:230 (oldFollowStep checks w.focusIs(kindReview)
// without checking w.target() == paneRight / !w.isHeldOff()).
//
// Under an R84 hold (w.keysOff == true, w.target() == paneNone), the keys are
// held off all code and not in the review, yet oldFollowStep still opens tabs.
func TestZZOfr1RunsWhileKeysHeldOff(t *testing.T) {
	r := newOldRig(t)
	w, s := r.w, r.s
	big2500 := r.item("big.txt", 2500)
	r.keysOn(big2500)
	w.holdOff(true)
	w.syncFocus(s.h)
	r.frames()
	if w.target() != paneNone {
		t.Fatalf("premise: target=%v want paneNone", w.target())
	}
	w.Run(s.h, CmdOldFollow)
	r.frames()
	r.frames()
	if len(r.olds()) != 0 {
		t.Fatalf("oldFollowStep opened %q while keys were held off (target=%v)", r.olds()[0].title, w.target())
	}
}
