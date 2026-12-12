package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Attack 7 (ui): Workspace.Run on NewEmpty's placeholder (noFile != nil) must
// do nothing (return false) and must not mutate tabs, sides, focus, or overlays,
// just like Workspace.Event drops non-focus input while noFile != nil.
func TestZZHydMailboxRunCommandsOnPlaceholderDoNothing(t *testing.T) {
	t.Run("tab_split_does_not_leak_placeholder_tab", func(t *testing.T) {
		w := emptyWorkspace(t, map[string]string{"a.go": "package a\n"}, nil)
		s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 1400}, sidesOff: true}
		s.frame()

		if w.Run(s.h, CmdTabSplit) {
			t.Errorf("CmdTabSplit on placeholder returned true, want false")
		}
		s.load("a.go")
		s.settle()

		for i, side := range w.TabsState() {
			for _, ts := range side.Tabs {
				if ts.Path == "" {
					t.Fatalf("side %d leaked placeholder tab with empty path into TabsState: %+v", i, side.Tabs)
				}
			}
		}
		if w.twoSides() {
			t.Fatalf("CmdTabSplit on placeholder left a second side open: %+v", w.TabsState())
		}
	})

	t.Run("review_and_overlays_do_not_activate_on_placeholder", func(t *testing.T) {
		w := emptyWorkspace(t, map[string]string{"a.go": "package a\n"}, nil)
		s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 1400}, sidesOff: true}
		s.frame()

		if w.Run(s.h, CmdReviewPane) {
			t.Errorf("CmdReviewPane on placeholder returned true, want false")
		}
		if w.Run(s.h, CmdFind) {
			t.Errorf("CmdFind on placeholder returned true, want false")
		}
		if w.Run(s.h, CmdQuickOpen) {
			t.Errorf("CmdQuickOpen on placeholder returned true, want false")
		}
		s.frame()
		if w.Focus() != "file" {
			t.Errorf("Focus() on placeholder = %q, want %q", w.Focus(), "file")
		}
		if w.inp != nil {
			t.Errorf("overlay input opened on placeholder: %+v", w.inp.kind)
		}
		if w.kside != paneLeft {
			t.Errorf("kside moved to %v on placeholder", w.kside)
		}
	})
}

// Attack 1 (ui): Post runs at the top of Frame, never during Event; a Post'd
// job that switches/opens a file does not change which editor receives an Event
// queued before the next Frame.
func TestZZHydMailboxPostDoesNotDrainDuringEvent(t *testing.T) {
	w := emptyWorkspace(t, map[string]string{
		"a.go": "alpha\n",
		"b.go": "beta\n",
	}, nil)
	s := newSurface(t, w)
	s.load("a.go")
	s.load("b.go")
	s.settle()
	// Show a.go.
	w.Open(s.h, "a.go", nil)
	s.frame()
	if w.Summary().File != "a.go" {
		t.Fatalf("premise: file = %q, want a.go", w.Summary().File)
	}

	// Post a switch to b.go (pending for the next Frame).
	w.Post(func(h port.Host) {
		_ = w.Open(h, "b.go", nil)
	}, nil)

	// An Event + ReplaceText before Frame must still land in a.go, not b.go!
	w.Event(s.h, port.KeyRelease{Key: port.KeyRune, Rune: 'Q'})
	ti := w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(min(a, b), max(a, b), "IN_A_")
	s.frame()

	if !strings.Contains(w.tabs["a.go"].doc.Buf.Snapshot().Text().String(), "IN_A_") {
		t.Errorf("typed text did not land in a.go: a=%q b=%q",
			w.tabs["a.go"].doc.Buf.Snapshot().Text().String(),
			w.tabs["b.go"].doc.Buf.Snapshot().Text().String())
	}
	if strings.Contains(w.tabs["b.go"].doc.Buf.Snapshot().Text().String(), "IN_A_") {
		t.Errorf("typed text leaked into b.go before Frame drained Post")
	}
}

// Attack 10 (ui): crumbDirsOf starts at gitTop even when a.go is opened right
// after NewEmpty under a deep subdir.
func TestZZHydMailboxAttack10CrumbsDirNamesTop(t *testing.T) {
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(top, "pkg", "sub")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := newMemStore(map[string]string{filepath.Join(root, "a.go"): "package sub\n"})
	m.noWatch = true
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store = root, m
	})
	s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 1400}, sidesOff: true}
	s.load("a.go")
	s.settle()
	dirs, name := w.crumbDirs()
	if name != "a.go" || len(dirs) == 0 || dirs[0] != filepath.Clean(top) {
		t.Fatalf("crumbs = %v / %q, want root %q", dirs, name, filepath.Clean(top))
	}
}
