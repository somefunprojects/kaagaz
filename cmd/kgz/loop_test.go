//go:build darwin || cgo

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

type nopHost struct{}

func (nopHost) Invalidate()            {}
func (nopHost) InvalidateAt(time.Time) {}
func (nopHost) WriteClipboard(string)  {}
func (nopHost) RequestPaste()          {}
func (nopHost) SetCursor(port.Cursor)  {}
func (nopHost) RequestFocus()          {}

// The window's close path is the product's: the options runLoop hands to
// giosurface.Main close the loop when the window closes, so a comment being
// typed is kept and comes back after a restart.
func TestWindowCloseClosesTheLoop(t *testing.T) {
	dir := t.TempDir()
	o := ui.LoopOptions{Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}, ManualAgent: true, Open: ui.Sample}
	l, err := openScratch(dir, true, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := windowOptions(l, "test", false)
	if opts.OnClose == nil {
		t.Fatal("the window's options have no close hook: closing the window would skip Loop.Close")
	}
	d := &ui.Driver{W: l.W, H: nopHost{}}
	if err := d.GoTo("func Dist"); err != nil {
		t.Fatal(err)
	}
	textsurface.New(l.W, textsurface.Options{Cols: 140, Rows: 60}).Frame(time.Now()) // Changed (R84 round 7: the key acts on what was painted)
	d.Chord('K', 0)
	d.Type("typed, then the window closed")
	if !l.W.Composing() {
		t.Fatal("comment box not open")
	}
	opts.OnClose() // what giosurface.Main does once the window is gone
	l2, err := openScratch(dir, false, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	if s := l2.W.Summary(); s.Drafts != 1 {
		t.Fatalf("after closing the window with the comment box open: %+v", s)
	}
}

// Each repository has a state directory of its own (marks.json is replaced
// whole by each writer: a shared one lost marks between two dt processes).
func TestRealStateDirPerRepository(t *testing.T) {
	base := t.TempDir()
	a, b := filepath.Join(base, "a", "repo"), filepath.Join(base, "b", "repo")
	for _, p := range []string{a, b} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	da, err := realStateDir("/state", a)
	if err != nil {
		t.Fatal(err)
	}
	db, _ := realStateDir("/state", b)
	da2, _ := realStateDir("/state", a+"/.")
	if da == db {
		t.Fatalf("two repositories share %s", da)
	}
	if da != da2 {
		t.Fatalf("one repository, two state directories: %s %s", da, da2)
	}
}
