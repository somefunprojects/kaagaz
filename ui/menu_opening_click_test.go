package ui

// Ways the opening right-click itself can close the right-click menu it just
// opened (menu.go). Each test opens the menu with a secondary press on a name
// in a Go file tab, delivers the events below, and asserts the menu stays open
// with the same rows and unchanged text, selection, and scroll.

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func openingClickRig(t *testing.T) (*surface, port.Point, []string, string, string, float64) {
	t.Helper()
	src := mrSrc + strings.Repeat("// pad line\n", 80)
	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": src}, "a.go", nil)
	fs := w.fileSide()
	at := strings.Index(src, "Foo() int")
	if at < 0 {
		t.Fatal("premise: Foo() int not found")
	}
	p := mrFilePoint(t, s, fs, at+1, false)
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.frame()

	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
	rows := meMenuOf(w)
	if len(rows) == 0 {
		t.Fatal("premise: secondary press on Foo did not open the menu")
	}
	ed := w.cur.ed
	return s, p, rows, ed.Text(), fmt.Sprint(ed.Selections().Ranges()), ed.ScrollY()
}

func checkOpeningClickKept(t *testing.T, s *surface, wantRows []string, wantText, wantSel string, wantScrollY float64) {
	t.Helper()
	w := s.w
	s.frame()
	if got := meMenuOf(w); !slices.Equal(got, wantRows) {
		t.Fatalf("menu closed or changed: got %q, want %q", got, wantRows)
	}
	ed := w.cur.ed
	if got := ed.Text(); got != wantText {
		t.Fatalf("text changed (len %d, want %d)", len(got), len(wantText))
	}
	if got := fmt.Sprint(ed.Selections().Ranges()); got != wantSel {
		t.Fatalf("selection changed: got %s, want %s", got, wantSel)
	}
	if got := ed.ScrollY(); got != wantScrollY {
		t.Fatalf("scroll changed: got %v, want %v", got, wantScrollY)
	}
}

// Guard: a small secondary drag, primary release (as macOS sends for a right
// button release), and pointer move keep the opened menu up.
func TestMenuOpeningClickMoveThenRelease(t *testing.T) {
	s, p, rows, text, sel, scrollY := openingClickRig(t)
	w := s.w
	dragged := port.Point{X: p.X + 3, Y: p.Y}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: dragged, Button: port.ButtonSecondary})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: dragged, Button: port.ButtonPrimary})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: dragged.X + 2, Y: dragged.Y}})
	checkOpeningClickKept(t, s, rows, text, sel, scrollY)
}

// Guard: releasing (as primary) 40 px away, outside the painted menu box,
// keeps the opened menu up.
func TestMenuOpeningClickReleaseOffTheMenu(t *testing.T) {
	s, p, rows, text, sel, scrollY := openingClickRig(t)
	w := s.w
	s.frame()
	off := port.Point{X: p.X - 40, Y: p.Y}
	if in(w.lay.dropR, off) {
		off = port.Point{X: w.lay.dropR.Max.X + 40, Y: p.Y}
	}
	if in(w.lay.dropR, off) {
		t.Fatalf("premise: release point %v is inside dropR %v", off, w.lay.dropR)
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: off, Button: port.ButtonPrimary})
	checkOpeningClickKept(t, s, rows, text, sel, scrollY)
}

// FAILS at 980e4c589: menuEvent closes the menu on any port.ScrollEvent,
// including a tiny precise trackpad delta (0, 0.5) or zero delta (0, 0),
// both before and after the opening click's release.
func TestMenuOpeningClickTinyScroll(t *testing.T) {
	for _, tc := range []struct {
		name         string
		afterRelease bool
		delta        port.Point
	}{
		{"before_release_small_delta", false, port.Point{X: 0, Y: 0.5}},
		{"before_release_zero_delta", false, port.Point{X: 0, Y: 0}},
		{"after_release_small_delta", true, port.Point{X: 0, Y: 0.5}},
		{"after_release_zero_delta", true, port.Point{X: 0, Y: 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, rows, text, sel, scrollY := openingClickRig(t)
			w := s.w
			if tc.afterRelease {
				w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary})
				s.frame()
			}
			w.Event(s.h, port.ScrollEvent{Delta: tc.delta, Pos: p, Precise: true})
			if !tc.afterRelease {
				w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary})
			}
			checkOpeningClickKept(t, s, rows, text, sel, scrollY)
		})
	}
}

// Guard: modifier-only ctrl strokes (KeyNone, ModCtrl) before and after the
// release keep the opened menu up.
func TestMenuOpeningClickModifierKey(t *testing.T) {
	s, p, rows, text, sel, scrollY := openingClickRig(t)
	w := s.w
	w.Event(s.h, port.Stroke{Key: port.KeyNone, Mods: port.ModCtrl})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary})
	w.Event(s.h, port.Stroke{Key: port.KeyNone, Mods: port.ModCtrl})
	checkOpeningClickKept(t, s, rows, text, sel, scrollY)
}
