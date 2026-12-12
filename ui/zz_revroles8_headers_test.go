package ui

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Between-frame moveTab (ctrl-cmd-right) changes the active tab on a side:
// stale fileHeads/sideDirs from the previously painted tab must not hit-test
// as crumbs for the new tab before the next frame.
func TestRevRoles8MoveTabStaleCrumbsBeforeFrame(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}

	t.Run("CollapseFileFileMoveTab", func(t *testing.T) {
		w, s, _ := newSearchIn(t, map[string]string{
			"sub1/a.go": "package sub1\n\nfunc Alpha() {}\n",
			"sub2/b.go": "package sub2\n\nfunc Beta() {}\n",
		})
		s.open("sub1/a.go")
		s.open("sub2/b.go")
		w.Open(s.h, "sub2/b.go", nil)
		s.settle()
		s.key("ctrl-cmd-right") // move sub2/b.go to paneRight
		s.settle()
		for _, v := range slices.Clone(w.sides[paneRight].tabs) {
			if v.kind != kindFile || v.file.path != "sub2/b.go" {
				w.closeView(s.h, paneRight, v)
			}
		}
		for _, v := range slices.Clone(w.sides[paneLeft].tabs) {
			if v.kind != kindFile || v.file.path != "sub1/a.go" {
				w.closeView(s.h, paneLeft, v)
			}
		}
		w.focusSide(s.h, paneLeft)
		s.frame()
		wantKinds(t, w, "file|file")
		if len(w.sides[paneLeft].tabs) != 1 || len(w.sides[paneRight].tabs) != 1 {
			t.Fatalf("setup: L=%d R=%d tabs", len(w.sides[paneLeft].tabs), len(w.sides[paneRight].tabs))
		}

		// Record the painted "sub2" crumb on paneRight.
		var sub2Pt port.Point
		found := false
		for _, c := range w.lay.fileHeads[paneRight].Crumbs {
			if c.Text == "sub2" {
				sub2Pt = port.Point{
					X: w.lay.head[paneRight].Min.X + c.X + c.W/2,
					Y: mid(w.lay.head[paneRight]).Y,
				}
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("setup: no 'sub2' crumb in paneRight header: %+v", w.lay.fileHeads[paneRight].Crumbs)
		}

		// Move sub1/a.go from paneLeft to paneRight -> paneLeft collapses,
		// surviving paneLeft now shows sub1/a.go (not sub2/b.go).
		w.moveTab(s.h, paneRight)
		if w.sides[paneLeft].cur == nil || w.sides[paneLeft].cur.file.path != "sub1/a.go" {
			t.Fatalf("setup: after moveTab cur=%v", w.sides[paneLeft].cur)
		}

		// BEFORE the next frame: sub2's crumb from the old painted tab must NOT
		// hit-test as a crumb for sub1/a.go, nor open sub2's directory dropdown.
		if dir := w.crumbAt(sub2Pt); dir != "" && filepath.Base(dir) == "sub2" {
			t.Errorf("between-frame after moveTab: crumbAt returned stale %q while paneLeft shows sub1/a.go", dir)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: sub2Pt})
		if w.dropdown.open() && filepath.Base(w.dropdown.dir) == "sub2" {
			t.Errorf("between-frame after moveTab: click opened stale sub2 dropdown %q while paneLeft shows sub1/a.go", w.dropdown.dir)
		}
	})

	t.Run("NonCollapseMoveTabLeavesStaleCrumbsOnSourceSide", func(t *testing.T) {
		w, s, _ := newSearchIn(t, map[string]string{
			"sub1/a.go": "package sub1\n\nfunc Alpha() {}\n",
			"sub2/b.go": "package sub2\n\nfunc Beta() {}\n",
		})
		s.open("sub2/b.go")
		s.open("sub1/a.go")
		w.focusSide(s.h, paneLeft)
		s.frame()
		if w.sides[paneLeft].cur.file.path != "sub1/a.go" {
			t.Fatalf("setup: left cur=%v", w.sides[paneLeft].cur.file.path)
		}

		var sub1Pt port.Point
		found := false
		for _, c := range w.lay.fileHeads[paneLeft].Crumbs {
			if c.Text == "sub1" {
				sub1Pt = port.Point{
					X: w.lay.head[paneLeft].Min.X + c.X + c.W/2,
					Y: mid(w.lay.head[paneLeft]).Y,
				}
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("setup: no 'sub1' crumb in paneLeft header: %+v", w.lay.fileHeads[paneLeft].Crumbs)
		}

		// Move sub1/a.go to paneRight; paneLeft now shows sub2/b.go.
		w.moveTab(s.h, paneRight)
		if w.sides[paneLeft].cur == nil || w.sides[paneLeft].cur.file.path != "sub2/b.go" {
			t.Fatalf("setup: after moveTab left cur=%v", w.sides[paneLeft].cur)
		}

		// BEFORE the next frame: clicking the old sub1 crumb position on paneLeft
		// must NOT return sub1 or open sub1's dropdown while paneLeft shows sub2/b.go.
		if dir := w.crumbAt(sub1Pt); dir != "" && filepath.Base(dir) == "sub1" {
			t.Errorf("between-frame after moveTab: crumbAt on paneLeft returned stale %q while paneLeft shows sub2/b.go", dir)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: sub1Pt})
		if w.dropdown.open() && filepath.Base(w.dropdown.dir) == "sub1" {
			t.Errorf("between-frame after moveTab: click on paneLeft opened stale sub1 dropdown %q while paneLeft shows sub2/b.go", w.dropdown.dir)
		}
	})
}

// In file|file, clicking the Decl (outline) crumb on the OTHER file side while
// an outline dropdown is open on the first side must switch focus and open the
// other side's outline, not treat it as a toggle-close of the first side's outline.
func TestRevRoles8OtherSideDeclCrumbWithOutlineOpen(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}
	w, s, _ := newSearchIn(t, map[string]string{
		"a.go": "package p\n\nfunc Alpha() {}\n",
		"b.go": "package p\n\nfunc Beta() {}\n",
	})
	w.Open(s.h, "b.go", nil)
	s.settle()
	s.key("ctrl-cmd-right")
	s.settle()
	wantKinds(t, w, "file|file")

	w.sides[paneLeft].cur.ed.SelectRange(paneHost{s.h}, len("package p\n\nfunc "), len("package p\n\nfunc "))
	w.sides[paneRight].cur.ed.SelectRange(paneHost{s.h}, len("package p\n\nfunc "), len("package p\n\nfunc "))
	w.focusSide(s.h, paneLeft)
	s.frame()
	s.frame()

	declPt := func(p paneID) port.Point {
		d := w.lay.fileHeads[p].Decl
		if d.W <= 0 {
			t.Fatalf("setup: side %d has no Decl crumb", p)
		}
		return port.Point{X: w.lay.head[p].Min.X + d.X + d.W/2, Y: mid(w.lay.head[p]).Y}
	}

	// Open paneLeft's outline dropdown.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: declPt(paneLeft)})
	s.frame()
	if !w.dropdown.open() || w.dropdown.side != paneLeft || w.dropdown.ed != w.sides[paneLeft].cur.ed {
		t.Fatalf("setup: paneLeft outline did not open: open=%v side=%v", w.dropdown.open(), w.dropdown.side)
	}

	// Click paneRight's Decl crumb while paneLeft's outline is open.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: declPt(paneRight)})
	s.frame()
	if !w.dropdown.open() || w.dropdown.side != paneRight || w.dropdown.ed != w.sides[paneRight].cur.ed || w.kside != paneRight {
		t.Fatalf("clicking paneRight Decl crumb while paneLeft outline open: open=%v side=%v kside=%v edMatch=%v",
			w.dropdown.open(), w.dropdown.side, w.kside, w.dropdown.ed == w.sides[paneRight].cur.ed)
	}
}

// In file|file with deep paths, stepping crumbBack on paneLeft must not leak
// onto paneRight when paneRight is focused.
func TestRevRoles8CrumbBackDoesNotLeakAcrossSides(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}
	w, s, _ := newSearchIn(t, map[string]string{
		"d1/d2/d3/d4/d5/d6/alpha.go": "package alpha\n",
		"x1/x2/x3/x4/x5/x6/beta.go":  "package beta\n",
	})
	s.size = port.Point{X: 700, Y: 500}
	s.open("d1/d2/d3/d4/d5/d6/alpha.go")
	s.open("x1/x2/x3/x4/x5/x6/beta.go")
	s.key("ctrl-cmd-right")
	s.settle()
	w.focusSide(s.h, paneLeft)
	s.frame()
	wantKinds(t, w, "file|file")

	if !w.lay.fileHeads[paneLeft].Prev.On || !w.lay.fileHeads[paneRight].Prev.On {
		t.Fatalf("setup: need Prev arrows on both sides: L=%+v R=%+v", w.lay.fileHeads[paneLeft].Prev, w.lay.fileHeads[paneRight].Prev)
	}

	// Step back crumbs on paneLeft.
	prevLeft := port.Point{
		X: w.lay.head[paneLeft].Min.X + w.lay.fileHeads[paneLeft].Prev.X + w.lay.fileHeads[paneLeft].Prev.W/2,
		Y: mid(w.lay.head[paneLeft]).Y,
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: prevLeft})
	s.frame()
	if !w.lay.fileHeads[paneLeft].Next.On {
		t.Fatalf("setup: paneLeft Prev click did not step crumbs back (Next.On=false)")
	}
	if w.lay.fileHeads[paneRight].Next.On {
		t.Fatalf("setup: paneRight should still be at default (Next.On=false)")
	}

	// Focus paneRight (without clicking paneRight's Prev arrow).
	w.focusSide(s.h, paneRight)
	s.frame()
	if w.lay.fileHeads[paneRight].Next.On {
		t.Errorf("focusing paneRight leaked paneLeft's crumbBack onto paneRight (paneRight Next.On became true)")
	}
}
