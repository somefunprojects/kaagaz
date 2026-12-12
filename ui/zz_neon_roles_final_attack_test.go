package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
)

func midRect(r port.Rect) port.Point {
	return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
}

// BIG 1: In file|file with a comment in the tray (so tray occupies the bottom
// of fileSide()), clicking a directory crumb on the unfocused file side's
// header calls focusSide -> relayout(), which moves the tray to that side and
// shrinks lay.body[paneRight]. relayout() then drops lay.tab[paneRight] even
// though lay.head[paneRight] did not change, causing pressCrumbs() to bail out
// and silently ignore the click.
func TestNeonRolesFinalUnfocusedCrumbWithTray(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{
		"sub1/a.go": "package sub1\n\nfunc Alpha() {}\n",
		"sub2/b.go": "package sub2\n\nfunc Beta() {}\n",
	})
	s.open("sub1/a.go")
	s.open("sub2/b.go")
	s.key("ctrl-cmd-right") // move sub2/b.go to paneRight
	s.settle()
	w.focusSide(s.h, paneLeft)
	s.frame()
	wantKinds(t, w, "file|file")

	// Add a draft comment on sub1/a.go so the comment tray is visible on fileSide().
	if _, err := w.cfg.Book.Add("sub1/a.go", comments.Selection{Start: 0, End: len("package sub1")}, "check sub1", comments.Human); err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	s.frame()
	if w.lay.tray.Dy() <= 0 {
		t.Fatalf("setup: expected visible comment tray, got %+v", w.lay.tray)
	}

	// Find the "sub2" crumb in paneRight's header.
	var sub2Pt port.Point
	found := false
	for _, c := range w.lay.fileHeads[paneRight].Crumbs {
		if c.Text == "sub2" {
			sub2Pt = port.Point{
				X: w.lay.head[paneRight].Min.X + c.X + c.W/2,
				Y: midRect(w.lay.head[paneRight]).Y,
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("setup: no 'sub2' crumb in paneRight header: %+v", w.lay.fileHeads[paneRight].Crumbs)
	}

	// Click sub2's crumb on the unfocused right file side.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: sub2Pt})
	s.frame()
	if w.kside != paneRight {
		t.Fatalf("clicking paneRight crumb did not focus paneRight: kside=%v", w.kside)
	}
	if !w.dropdown.open() || filepath.Base(w.dropdown.dir) != "sub2" {
		dir := ""
		if w.dropdown != nil {
			dir = w.dropdown.dir
		}
		t.Errorf("clicking unfocused file side's 'sub2' crumb with tray visible did not open sub2 dropdown (open=%v dir=%q)",
			w.dropdown.open(), dir)
	}
}

// BIG 2: In file|file, both file editors record inline comment box hits under
// pane=paneLeft, item=0 in local editor coordinates.
// (a) Hovering an open comment box on the unfocused file side passes
// boxPane=noSide to shapeOf(), returning CursorDefault instead of CursorText.
// (b) Clicking an open draft box on the right file side when the left file side
// also has an open box at the same local Y matches the left side's boxHit first
// and opens the LEFT file's draft instead of the RIGHT file's draft.
func TestNeonRolesFinalFileFileBoxHoverAndClick(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{
		"a.go": "package p\n\nfunc Alpha() {}\n",
		"b.go": "package p\n\nfunc Beta() {}\n",
	})
	s.open("a.go")
	s.open("b.go")
	s.key("ctrl-cmd-right") // b.go in paneRight
	s.settle()
	wantKinds(t, w, "file|file")

	va, err := w.cfg.Book.Add("a.go", comments.Selection{Start: 0, End: len("package p")}, "draft on alpha", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	vb, err := w.cfg.Book.Add("b.go", comments.Selection{Start: 0, End: len("package p")}, "draft on beta", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	w.box.open = map[comments.ID]bool{va.ID: true, vb.ID: true}
	w.focusSide(s.h, paneLeft)
	s.frame()

	// Locate vb's painted boxHit (in paneRight's local coordinates).
	var rightHit *boxHit
	for i := range w.box.hits {
		if w.box.hits[i].id == vb.ID {
			rightHit = &w.box.hits[i]
			break
		}
	}
	if rightHit == nil {
		t.Fatalf("setup: no boxHit painted for b.go's draft %q (hits=%d)", vb.ID, len(w.box.hits))
	}
	tRect := intersect(rightHit.text, rightHit.r)
	if tRect.Dy() < 2 {
		t.Fatalf("setup: b.go draft text rect not visible: %+v", tRect)
	}
	rightBody := w.lay.body[paneRight]
	ptInRightBox := port.Point{
		X: rightBody.Min.X + tRect.Min.X + min(float32(10), tRect.Dx()/2),
		Y: rightBody.Min.Y + (tRect.Min.Y+tRect.Max.Y)/2,
	}

	t.Run("HoverUnfocusedBoxShowsTextCursor", func(t *testing.T) {
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: ptInRightBox})
		if got := w.shapeAt(ptInRightBox); got != port.CursorText {
			t.Errorf("hovering draft box text on unfocused file side: cursor=%v, want CursorText", got)
		}
	})

	t.Run("ClickRightSideBoxOpensRightDraft", func(t *testing.T) {
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: ptInRightBox})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: ptInRightBox})
		s.frame()
		if w.comp == nil {
			t.Fatalf("clicking draft box on paneRight did not open composer")
		}
		if w.comp.edit != vb.ID || w.comp.tab.path != "b.go" {
			t.Errorf("clicking b.go's draft box in paneRight opened edit=%q path=%q, want edit=%q path=%q",
				w.comp.edit, w.comp.tab.path, vb.ID, "b.go")
		}
	})
}

// BIG 3: closemodal.go calls w.setFocus(nopHost{}, w.fileSide()), mixing a
// physical side (w.fileSide()) with setFocus's role parameter (paneLeft=file,
// paneRight=list). When sides are swapped (review on paneLeft, file on
// paneRight), cancelling the close modal gives focus to the review instead of
// keeping it on the file.
func TestNeonRolesFinalCloseModalCancelSwappedSides(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{
		"a.go": "package p\n\nfunc Alpha() {}\n",
	})
	// Swap sides: move review to paneLeft, then move a.go to paneRight.
	w.focusSide(s.h, paneRight)
	s.key("ctrl-cmd-left")
	s.settle()
	w.switchTab(s.h, w.tabs["a.go"])
	s.key("ctrl-cmd-right")
	s.settle()
	wantKinds(t, w, "review|file")
	if w.fileSide() != paneRight || w.listSide() != paneLeft {
		t.Fatalf("setup: fileSide=%v listSide=%v, want paneRight, paneLeft", w.fileSide(), w.listSide())
	}

	// Make a.go unsaved and keep focus on it.
	w.focusSide(s.h, paneRight)
	s.frame()
	s.typeText("// edit\n")
	s.frame()
	if w.Focus() != "file" || w.kside != paneRight {
		t.Fatalf("setup: Focus=%q kside=%v", w.Focus(), w.kside)
	}

	var gotOutcome Outcome
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) { gotOutcome = o })
	if !w.CloseModalOpen() {
		t.Fatalf("setup: close modal did not open")
	}
	w.TestAnswerCloseModal(ChooseCancel)
	if gotOutcome.Kind != OutcomeCancelled {
		t.Fatalf("setup: expected OutcomeCancelled, got %v", gotOutcome.Kind)
	}
	if w.Focus() != "file" || w.kside != paneRight {
		t.Errorf("cancelling close modal with swapped sides (review|file) moved focus to Focus=%q kside=%v, want file / paneRight",
			w.Focus(), w.kside)
	}
}

// BIG 4: In results|results, both multibuffers assign ItemIDs independently
// starting from 1. Opening a comment composer in one results side paints the
// composer box in the OTHER results side too when both show the same file at
// the same ItemID (mbcomments.go checks c.tab == t && c.mbItem == id without
// checking which mbPane hosts the composer).
func TestNeonRolesFinalResultsResultsComposerIsolation(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{
		"a.go": "package p\n\nfunc Alpha() {}\n",
		"b.go": "package p\n\nfunc Beta() {}\n",
	})

	// Open first results tab ("ResA") and move it to paneLeft.
	rng := []mbuf.Lines{{First: 1, Last: 3}}
	if err := w.openResults(s.h, byShow+"t1", "ResA", []mbExcerpt{{spec: "a.go:1-3", path: "a.go", ranges: rng}}, false); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.key("ctrl-cmd-left") // move ResA to paneLeft
	s.settle()

	// Open second results tab ("ResB") and move it to paneRight.
	if err := w.openResults(s.h, byShow+"t2", "ResB", []mbExcerpt{{spec: "a.go:1-3", path: "a.go", ranges: rng}}, false); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.key("ctrl-cmd-right") // move ResB to paneRight
	s.settle()
	if w.whereIs(w.sides[paneLeft].cur) != paneLeft || w.sides[paneLeft].cur.kind != kindResults {
		t.Fatalf("setup: paneLeft kind=%v", w.sides[paneLeft].cur.kind)
	}
	if w.whereIs(w.sides[paneRight].cur) != paneRight || w.sides[paneRight].cur.kind != kindResults {
		t.Fatalf("setup: paneRight kind=%v", w.sides[paneRight].cur.kind)
	}
	wantKinds(t, w, "results|results")
	resA := w.sides[paneLeft].cur.res
	resB := w.sides[paneRight].cur.res
	w.focusSide(s.h, paneRight)
	s.frame()

	// Find the code item IDs in resA and resB.
	codeItem := func(mb *mbPane) view.ItemID {
		snap := mb.m.Snapshot()
		for i := 0; i < snap.Len(); i++ {
			if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil {
				return it.ID
			}
		}
		return 0
	}
	idA := codeItem(resA)
	idB := codeItem(resB)
	if idA == 0 || idB == 0 {
		t.Fatalf("setup: missing code items: idA=%v idB=%v", idA, idB)
	}

	w.focusSide(s.h, paneRight)
	resB.list.FocusItem(paneHost{s.h}, idB)
	s.frame()
	s.key("cmd-K")
	s.frame()
	if w.comp == nil || w.comp.mbItem != idB {
		t.Fatalf("setup: composer did not open in resB (comp=%+v)", w.comp)
	}
	edA := resA.list.EditorOf(idA)
	if edA == nil {
		t.Fatalf("setup: resA excerpt editor is nil")
	}
	if _, ok := edA.BoxRect(composeKey); ok {
		t.Errorf("comment composer opened in paneRight (resB) was also painted in paneLeft (resA)")
	}
}

// Neighbour probe: Keys tab in a list-only side, Focus/CaretIn, and click on
// Keys header must not poison review's OffText/Refused.
func TestNeonRolesFinalKeysListOnlyAndHeaderPoison(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{
		"a.go": "package p\n\nfunc Alpha() {}\n",
	})
	// Focus review (paneRight) and open Keys there, then close review so paneRight
	// is a list-only side holding ONLY Keys.
	w.focusSide(s.h, paneRight)
	s.frame()
	s.key("cmd-shift-/") // open Keys in paneRight
	s.frame()
	if w.Focus() != "keys" || w.CaretIn() != "keys" {
		t.Fatalf("Keys in list side: Focus=%q CaretIn=%q, want keys/keys", w.Focus(), w.CaretIn())
	}
	// Close review tab so paneRight has ONLY Keys.
	if rv := w.reviewTab(); rv != nil {
		w.closeView(s.h, w.whereIs(rv), rv)
	}
	s.frame()
	if w.Focus() != "keys" || w.CaretIn() != "keys" {
		t.Fatalf("Keys alone in list-only side: Focus=%q CaretIn=%q, want keys/keys", w.Focus(), w.CaretIn())
	}
	// Code command must refuse as Keys, not "the review".
	s.key("cmd-K")
	s.frame()
	if msg := w.Message(); !strings.Contains(msg, "Keys") {
		t.Errorf("code command in list-only Keys tab said %q, want mention of Keys", msg)
	}
	// Reset review list OffText/Refused, then click Keys' header (not "?").
	if l := w.rv.code.list; l != nil {
		l.OffText, l.Refused = false, false
		hdr := w.lay.head[paneRight]
		pt := port.Point{X: hdr.Min.X + 20, Y: midRect(hdr).Y}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt})
		if l.OffText || l.Refused {
			t.Errorf("clicking Keys tab header in list-only side poisoned review list OffText=%v Refused=%v", l.OffText, l.Refused)
		}
	}
}
