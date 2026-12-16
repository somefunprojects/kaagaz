package ui

// SetOpened (host/open-starts-gopls, the front's ruling of 2026-12-14):
// showIn tells the func the absolute path of a .go file the person's own
// act shows; a show the host asks for (showAt: Workspace.Open,
// Opening.Show, the wire's Show, dt open), session restore and a non-.go
// file tell it nothing.

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func openedFiles() map[string]string {
	return map[string]string{"a.go": "package a\n", "b.go": "package a\n", "c.go": "package a\n", "d.go": "package a\n", "n.md": "# n\n"}
}

// openedRig is gatedWorkspace with SetOpened recording each path told
// (the UI goroutine: the test's).
func openedRig(t *testing.T) (*Workspace, *surface, *Control, *[]string) {
	t.Helper()
	w, s := openedWorkspace(t)
	ctl := NewControl(w, wire.NewHub(nil))
	var got []string
	ctl.SetOpened(func(p string) { got = append(got, p) })
	s.settle()
	return w, s, ctl, &got
}

// openedWorkspace is gatedWorkspace with quick open listing its files.
func openedWorkspace(t *testing.T) (*Workspace, *surface) {
	t.Helper()
	w, _, s := gatedWorkspace(t, openedFiles())
	var ps []string
	for p := range openedFiles() {
		ps = append(ps, p)
	}
	slices.Sort(ps)
	w.SetPaths(func(context.Context, bool) ([]string, error) { return ps, nil })
	return w, s
}

// offUI runs fn (a Load: never on the UI goroutine) while the test pumps.
func (s *surface) offUI(fn func() error) {
	s.t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	if err := s.pumpUntil(done); err != nil {
		s.t.Fatal(err)
	}
}

// told: the paths told since the last call, as names under the root.
func told(w *Workspace, got *[]string) []string {
	var out []string
	for _, p := range *got {
		rel, _ := filepath.Rel(w.cfg.Root, p)
		out = append(out, filepath.ToSlash(rel))
		if !filepath.IsAbs(p) {
			out[len(out)-1] = "not absolute: " + p
		}
	}
	*got = nil
	return out
}

func (s *surface) openedQuick(name string) {
	s.t.Helper()
	s.quickOpen()
	s.typ(name)
	s.settle()
	s.press(port.KeyEnter, 0)
	s.until("quick open "+name, func() bool { s.frame(); return s.w.cur.path == name })
	s.settle()
}

func wantTold(t *testing.T, w *Workspace, got *[]string, what string, want ...string) {
	t.Helper()
	if g := told(w, got); !slices.Equal(g, want) {
		t.Fatalf("%s: told %q, want %q", what, g, want)
	}
}

// Every own path drivable headless tells the func once, with the path.
func TestOpenedOwnOpens(t *testing.T) {
	w, s, _, got := openedRig(t)
	wantTold(t, w, got, "the window's first file (not shown by the person)")
	s.openedQuick("b.go")
	wantTold(t, w, got, "quick open", "b.go")
	s.pressTab("a.go", false)
	wantTold(t, w, got, "a pointer press on a.go's tab", "a.go")
	w.Run(s.h, CmdNavBack)
	s.settle()
	if w.cur.path != "b.go" {
		t.Fatalf("back: %s shown", w.cur.path)
	}
	wantTold(t, w, got, "back (no open)")
	w.Run(s.h, CmdNavForward)
	s.settle()
	wantTold(t, w, got, "forward (no open)")
	s.openedQuick("c.go")
	wantTold(t, w, got, "quick open", "c.go")
	s.openedQuick("n.md")
	wantTold(t, w, got, "a non-.go file")
	if !w.switchTab(s.h, w.tabs["n.md"]) {
		s.settle() // already shown: the switch shows nothing
	}
	wantTold(t, w, got, "a press on the shown tab")
}

// The host's shows tell nothing: Workspace.Open (new and already open),
// Opening.Show, the wire's Show (dt open), and the counter is back at 0
// after each, after a failed one too: the next own open tells.
func TestOpenedHostShowsTellNothing(t *testing.T) {
	w, s, ctl, got := openedRig(t)
	s.open("b.go")
	wantTold(t, w, got, "Workspace.Open of a file not open")
	s.open("a.go")
	wantTold(t, w, got, "Workspace.Open of a file open in a tab")
	if err := w.Open(s.h, "missing.go", nil); err == nil {
		s.settle()
	}
	s.settle()
	o, err := w.Want("c.go")
	if err != nil {
		t.Fatal(err)
	}
	s.offUI(func() error { return o.Load(context.Background()) })
	if err := o.Show(s.h, nil); err != nil || w.cur.path != "c.go" {
		t.Fatalf("Opening.Show: %v, %s shown", err, w.cur.path)
	}
	s.settle()
	wantTold(t, w, got, "Opening.Show")
	for _, name := range []string{"d.go", "b.go"} { // a new file, then one open in a tab
		_, errs := showAsync(ctl, name, &wire.LineRange{From: 1, To: 1})
		if err := s.pumpUntil(errs); err != nil {
			t.Fatal(err)
		}
		s.settle()
		if w.cur.path != name {
			t.Fatalf("wire Show %s: %s shown", name, w.cur.path)
		}
		wantTold(t, w, got, "the wire's Show (dt open) of "+name)
	}
	s.openedQuick("a.go")
	wantTold(t, w, got, "an own open after the host's", "a.go")
}

// A host show the person's use made late lands in the background; the
// person's CmdShowBackground then shows it through showAt: nothing told.
func TestOpenedShowBackgroundTellsNothing(t *testing.T) {
	w, s, _, got := openedRig(t)
	o, err := w.Want("b.go")
	if err != nil {
		t.Fatal(err)
	}
	defer o.End()
	s.offUI(func() error { return o.Load(context.Background()) })
	s.typeText("x") // the person used the screen since it was asked
	if err := o.Show(s.h, nil); err != nil || !o.Background() {
		t.Fatalf("Show: %v, background %v", err, o.Background())
	}
	s.settle()
	if !w.Run(s.h, CmdShowBackground) {
		t.Fatal("no show background")
	}
	s.settle()
	if w.cur.path != "b.go" {
		t.Fatalf("show background: %s shown", w.cur.path)
	}
	wantTold(t, w, got, "CmdShowBackground of a host's late open")
}

// Session restore (Load, PutBack, PutSides) tells nothing.
func TestOpenedSessionRestoreTellsNothing(t *testing.T) {
	w, s, _, got := openedRig(t)
	for _, name := range []string{"b.go", "c.go"} {
		s.offUI(func() error { return w.Load(context.Background(), name) })
	}
	w.PutBack(TabState{Path: "b.go"})
	w.PutSides([]string{"a.go", "b.go"}, SideState{Tabs: []TabState{{Path: "c.go"}}, Active: 0}, SidesLayout{Share: 0.5})
	s.settle()
	wantTold(t, w, got, "session restore")
}

// No func, or a nil one: an own open is safe.
func TestOpenedNilSafe(t *testing.T) {
	w, s := openedWorkspace(t)
	s.settle()
	s.openedQuick("b.go") // never set
	ctl := NewControl(w, wire.NewHub(nil))
	ctl.SetOpened(nil)
	s.openedQuick("c.go")
}

// R124 (b): while any .go document is unsaved (goUnsaved: a save in flight
// too), an own open tells nothing: the open would run the feed a click
// uses. An unsaved non-.go file does not stop it; after the save it tells.
func TestOpenedNotWhileGoUnsaved(t *testing.T) {
	w, s, _, got := openedRig(t)
	s.openedQuick("n.md")
	s.typeText("x")
	s.openedQuick("b.go")
	wantTold(t, w, got, "an own open with only n.md unsaved", "b.go")
	s.typeText("// x\n")
	s.openedQuick("a.go")
	if !w.switchTab(s.h, w.tabs["b.go"]) {
		t.Fatal("no tab switch")
	}
	s.settle()
	w.Run(s.h, CmdNavBack)
	s.settle()
	wantTold(t, w, got, "own opens while b.go is unsaved")
	if !w.switchTab(s.h, w.tabs["b.go"]) {
		t.Fatal("no tab switch")
	}
	s.settle()
	w.Run(s.h, CmdSave)
	s.until("b.go saved", func() bool { s.frame(); return !w.goUnsaved(true) })
	*got = nil
	s.openedQuick("c.go")
	wantTold(t, w, got, "an own open after the save", "c.go")
}

// R124: a press on a tab still open, and the person's reopen of a closed
// .go tab (CmdTabReopen), each tell once; the close between tells nothing
// (the front's scope ruling: the tab a close reveals is no open).
func TestOpenedTabPressAndReopenTellOnce(t *testing.T) {
	w, s, _, got := openedRig(t)
	s.openedQuick("b.go")
	wantTold(t, w, got, "quick open b.go", "b.go")
	for _, name := range []string{"a.go", "b.go"} {
		s.pressTab(name, false)
		wantTold(t, w, got, "a pointer press on the open tab "+name, name)
	}
	w.Run(s.h, CmdTabClose)
	s.settle()
	if w.cur == nil || w.cur.path != "a.go" {
		t.Fatalf("after the close: %v shown, want a.go", w.cur)
	}
	wantTold(t, w, got, "the close revealing a.go")
	w.Run(s.h, CmdTabReopen)
	s.until("b.go reopened", func() bool { s.frame(); return w.cur.path == "b.go" })
	s.settle()
	wantTold(t, w, got, "CmdTabReopen b.go", "b.go")
}
