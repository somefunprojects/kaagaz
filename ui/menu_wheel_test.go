package ui

// A wheel with the right-click menu open is taken and does nothing (front
// 2026-12-13, menu.go menuEvent): a trackpad's two-finger click scrolls a
// little, and the opening click must not close the menu it opened. The
// crumbs' list (a dropdown, not a menu) still scrolls by the wheel.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// A large wheel over the text, the menu's box and the other side: the menu
// stays with its rows and nothing on screen moves; esc closes it and the
// next wheel scrolls the text.
func TestMenuWheelLargeDoesNothing(t *testing.T) {
	r := newDefRig(t)
	r.c.keep = true
	r.rpress(r.point("Helper"))
	r.frame()
	rows := r.menu()
	if rows == nil {
		t.Fatal("premise: no menu")
	}
	text, caret, top := r.text(), r.caretAt(), r.w.cur.ed.ScrollY()
	// The file's colouring is in before the snapshot: it comes off the UI
	// goroutine, Busy does not count it, and a frame after it paints the
	// same text in other runs.
	for d, deadline := r.w.cur.doc, time.Now().Add(20*time.Second); ; time.Sleep(time.Millisecond) {
		if toks := r.w.syntax.Tokens(d.Buf, d.Path); toks != nil && toks.Rev() == d.Buf.Snapshot().Rev() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("colouring never arrived")
		}
	}
	r.frame()
	painted := slices.Clone(r.c.texts)
	if r.frame(); !slices.Equal(r.c.texts, painted) {
		t.Fatal("premise: the frame still changes with the colouring in and no input")
	}
	box := r.w.lay.dropR
	for _, at := range []struct {
		name string
		p    port.Point
	}{
		{"the text", port.Point{X: r.w.fileRect().Min.X + 100, Y: r.w.fileRect().Max.Y - 40}},
		{"the menu's box", port.Point{X: (box.Min.X + box.Max.X) / 2, Y: (box.Min.Y + box.Max.Y) / 2}},
		{"the other side", port.Point{X: r.w.reviewRect().Min.X + 50, Y: r.w.reviewRect().Min.Y + 50}},
	} {
		for _, d := range []float32{700, -700, 5000} { // many rows, both ways
			r.w.Event(r.h, port.ScrollEvent{Pos: at.p, Delta: port.Point{Y: d}})
			r.frame()
		}
		if got := r.menu(); !slices.Equal(got, rows) {
			t.Fatalf("a wheel over %s: menu %q, want %q", at.name, got, rows)
		}
		if r.text() != text || r.caretAt() != caret || r.selected() != "" || r.w.cur.ed.ScrollY() != top {
			t.Fatalf("a wheel over %s: caret %d (want %d), scroll %v (want %v)", at.name, r.caretAt(), caret, r.w.cur.ed.ScrollY(), top)
		}
		if !slices.Equal(r.c.texts, painted) {
			t.Fatalf("a wheel over %s changed the painted frame", at.name)
		}
	}
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	r.frame()
	if r.menu() != nil {
		t.Fatal("esc did not close the menu")
	}
	r.w.Event(r.h, port.ScrollEvent{Pos: port.Point{X: r.w.fileRect().Min.X + 100, Y: r.w.fileRect().Min.Y + 100}, Delta: port.Point{Y: 700}})
	r.frame()
	if r.w.cur.ed.ScrollY() == top {
		t.Fatal("the wheel after esc did not scroll the text")
	}
}

// A wheel while a row is armed (a primary press held on it): the release on
// the row still runs it.
func TestMenuWheelWhileRowArmed(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper"))
	r.frame()
	p := r.menuRow("Paste")
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	for _, d := range []float32{0.5, 700, -700} {
		r.w.Event(r.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: d}, Precise: true})
		r.frame()
	}
	if r.menu() == nil || r.w.dropdown.armed < 0 {
		t.Fatalf("the wheel closed the menu or disarmed the row: %q", r.menu())
	}
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	r.frame()
	if r.h.paste != 1 || r.menu() != nil {
		t.Fatalf("the release on the armed row: paste asked %d times, menu %q", r.h.paste, r.menu())
	}
}

// The crumbs' list is not the menu: a wheel over it scrolls it, and one
// over the text scrolls the text with the list staying open.
func TestMenuWheelCrumbListUntouched(t *testing.T) {
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"dir/a.go": "package a\n" + strings.Repeat("// more\n", 300)}
	for i := range 120 {
		files[fmt.Sprintf("dir/f%03d.txt", i)] = "one\n"
	}
	for f, body := range files {
		p := filepath.Join(top, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w, _, s := newMemWorkspace(t, nil, "dir/a.go", func(c *Config) {
		c.Root, c.Store = top, filestore.Local{Poll: 20 * time.Millisecond}
	})
	s.c.keep = true
	s.settle()
	s.pressCrumb("dir")
	if !s.shows("f000.txt") || s.shows("f119.txt") {
		t.Fatal("premise: the long list should show its head only")
	}
	ed := w.FileEditor()
	y := ed.ScrollY()
	w.Event(s.h, port.ScrollEvent{Pos: s.rowAt("f000.txt"), Delta: port.Point{Y: 1e6}})
	s.frame()
	if !s.shows("f119.txt") || s.shows("f000.txt") || ed.ScrollY() != y {
		t.Fatalf("a wheel over the list: list end shown %v, text scroll %v (was %v)", s.shows("f119.txt"), ed.ScrollY(), y)
	}
	out := w.lay.dropR
	w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: out.Max.X + 40, Y: w.fileRect().Max.Y - 40}, Delta: port.Point{Y: 300}})
	s.frame()
	if !w.dropdown.open() || w.dropdown.isMenu() || !s.shows("f119.txt") {
		t.Fatal("a wheel over the text closed or moved the list")
	}
	if ed.ScrollY() == y {
		t.Fatal("a wheel over the text with the list open did not scroll the text")
	}
}
