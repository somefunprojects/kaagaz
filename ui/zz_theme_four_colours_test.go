package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The four colours a host may set apart (view.Theme.Caret, Tints.ListRow,
// FindTick, Thumb), read off the frame: set, exactly their uses change;
// unset again, the next frame is back to the source.

const (
	fourListRow = port.Color(0x336699FF)
	fourCaret   = port.Color(0xCC3300FF)
	fourTick    = port.Color(0x0055AAFF)
)

// recFrameOf is one frame of s's workspace on a canvas that keeps its fills.
func recFrameOf(s *surface) *recCanvas {
	c := &recCanvas{}
	s.w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, c, testShaper{W: 8})
	return c
}

// rowFills counts the fills of col one list row (NoticeRow) high.
func rowFills(c *recCanvas, th view.Theme, col port.Color) int {
	n := 0
	for _, f := range c.fills {
		if f.col == col && f.r.Dy() == th.Space.NoticeRow {
			n++
		}
	}
	return n
}

func anyFill(c *recCanvas, col port.Color, ok func(port.Rect) bool) bool {
	for _, f := range c.fills {
		if f.col == col && (ok == nil || ok(f.r)) {
			return true
		}
	}
	return false
}

// Quick Open's row is ListRow, the code's selection in the same frame
// stays Selection; unset again, the row is Selection.
func TestZZFourColoursQuickOpenRow(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	w.SetTheme(view.Theme{SolidCaret: true, Tints: view.Tints{ListRow: fourListRow}})
	w.cur.ed.SelectRange(s.h, 0, 7) // "package"
	s.frame()
	s.quickOpen()
	c := recFrameOf(s)
	th := w.Theme()
	if rowFills(c, th, fourListRow) != 1 || rowFills(c, th, th.Tints.Selection) != 0 {
		t.Fatalf("quick open: %d rows of ListRow, %d of Selection", rowFills(c, th, fourListRow), rowFills(c, th, th.Tints.Selection))
	}
	if !anyFill(c, th.Tints.Selection, func(r port.Rect) bool { return r.Dy() != th.Space.NoticeRow }) || th.Tints.Selection != view.DefaultTheme(true).Tints.Selection {
		t.Error("the code's selection is not Tints.Selection in the same frame")
	}
	w.SetTheme(view.Theme{SolidCaret: true})
	c = recFrameOf(s)
	th = w.Theme()
	if rowFills(c, th, th.Tints.Selection) != 1 || anyFill(c, fourListRow, nil) {
		t.Error("ListRow unset: the row is not Selection on the next frame")
	}
}

// The outline's list under the crumb (crumbs.go paintDrop: the row that
// holds the caret) and the symbol list (symbol.go) paint ListRow.
func TestZZFourColoursOutlineAndSymbolRows(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	w.SetTheme(view.Theme{SolidCaret: true, Tints: view.Tints{ListRow: fourListRow}})
	s.caretTo(13)
	s.pressDecl()
	s.frame()
	if !w.dropdown.open() {
		t.Fatal("premise: the outline list did not open")
	}
	c := recFrameOf(s)
	th := w.Theme()
	if rowFills(c, th, fourListRow) != 1 || rowFills(c, th, th.Tints.Selection) != 0 {
		t.Fatalf("outline list: %d rows of ListRow, %d of Selection", rowFills(c, th, fourListRow), rowFills(c, th, th.Tints.Selection))
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	press(t, w, s.h, "cmd-shift-O")
	s.frame()
	if w.inp == nil || w.inp.kind != inputSymbolFile {
		t.Fatal("premise: the symbol list did not open")
	}
	c = recFrameOf(s)
	if rowFills(c, th, fourListRow) != 1 || rowFills(c, th, th.Tints.Selection) != 0 {
		t.Fatalf("symbol list: %d rows of ListRow, %d of Selection", rowFills(c, th, fourListRow), rowFills(c, th, th.Tints.Selection))
	}
}

// FindTick: find's ticks in the lane; the current match's own background
// stays FindCurrent. Set after the matches are ticked: the next frame.
func TestZZFourColoursFindTicks(t *testing.T) {
	text := "package a\n" + strings.Repeat("alpha beta\n", 400)
	w, s := newFind(t, map[string]string{"a.go": text})
	s.chord('f', 0)
	s.typ("beta")
	s.settle()
	if w.FindCount() == "" {
		t.Fatal("premise: no matches")
	}
	lane := func(r port.Rect) bool { return r.Dx() <= w.th.Space.Lane/2 && r.Dy() <= w.th.Space.Lane/2 }
	c := recFrameOf(s)
	if !anyFill(c, w.Theme().Tints.FindCurrent, lane) {
		t.Fatal("premise: no find tick of FindCurrent")
	}
	w.SetTheme(view.Theme{SolidCaret: true, Tints: view.Tints{FindTick: fourTick}})
	c = recFrameOf(s)
	th := w.Theme()
	if !anyFill(c, fourTick, lane) || anyFill(c, th.Tints.FindCurrent, lane) {
		t.Error("FindTick set: the ticks are not FindTick on the next frame")
	}
	if !anyFill(c, th.Tints.FindCurrent, func(r port.Rect) bool { return r.Dx() > th.Space.Lane }) {
		t.Error("the current match's background is not FindCurrent")
	}
}

// Caret: the file's caret, the find box's caret; the focused tab's
// underline stays You.
func TestZZFourColoursCaretNotTheTabUnderline(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n", "b.go": "package a\n"})
	s.open("b.go") // two tabs: a strip, its focused tab underlined
	w.Event(s.h, port.FocusEvent{Focused: true})
	w.SetTheme(view.Theme{SolidCaret: true, Caret: fourCaret})
	s.frame()
	th := w.Theme()
	caret := func(r port.Rect) bool { return r.Dx() == 1.5 }
	bar := func(r port.Rect) bool { return r.Dy() == th.Space.Bar && r.Dx() > th.Space.Bar }
	c := recFrameOf(s)
	if !anyFill(c, fourCaret, caret) || anyFill(c, th.You, caret) {
		for _, f := range c.fills {
			if f.col == fourCaret || f.col == th.You {
				t.Logf("%v %08x", f.r, uint32(f.col))
			}
		}
		t.Fatal("the file's caret is not Caret")
	}
	if !anyFill(c, th.You, bar) || anyFill(c, fourCaret, bar) {
		t.Error("the focused tab's underline is not You")
	}
	s.chord('f', 0)
	s.frame()
	if w.CaretIn() != "find" {
		t.Fatal("premise: the caret is not in the find box")
	}
	c = recFrameOf(s)
	if !anyFill(c, fourCaret, caret) || anyFill(c, th.You, caret) {
		t.Error("the find box's caret is not Caret")
	}
}

// A frame's legend names the four when set apart; unset, the names of
// their sources, as before.
func TestZZFourColoursNamed(t *testing.T) {
	for _, dark := range []bool{true, false} {
		d := view.DefaultTheme(dark)
		m := ColorNames(d)
		for _, n := range m {
			if n == "caret" || n == "list-row" || n == "find-tick" || n == "thumb" {
				t.Errorf("dark=%v: %q named with nothing set apart", dark, n)
			}
		}
		if m[d.CaretColor()] != "accent" || m[d.ListRowColor()] != "sel" || m[d.ThumbColor()] != "pill" || len(m) != len(ColorNames(view.Theme{Light: !dark})) {
			t.Errorf("dark=%v: unset, the four are not named as their sources", dark)
		}
		s := view.Theme{Light: !dark, Caret: 0x010203FF, Tints: view.Tints{ListRow: 0x040506FF, FindTick: 0x070809FF, Thumb: 0x0A0B0CFF}}
		m = ColorNames(s)
		if m[0x010203FF] != "caret" || m[0x040506FF] != "list-row" || m[0x0A0B0CFF] != "thumb" || m[0x070809FF] != "" {
			t.Errorf("dark=%v: set apart, the names are %q %q %q, and FindTick (unnamed, as FindCurrent) %q", dark, m[0x010203FF], m[0x040506FF], m[0x0A0B0CFF], m[0x070809FF])
		}
	}
}
