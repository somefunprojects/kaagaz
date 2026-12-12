package ui

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (rev2-be-flake) attacks on be-flake f079a121: the one rule for
// a superseded open (supersede, adopt, letGo) and the tab's place at its
// request's place (openTabAt), against the order of opens' own promises
// (workspace.go, "the order of opens": a stalled newer request still wins
// when it lands) and R82 "order fixed".

// personOpen is an open of the person's (breadcrumbs, a comment, a jump:
// openThen), shown when it is its turn.
func personOpen(w *Workspace, h port.Host, name string) {
	w.openThen(h, name, func(h port.Host, t *tab, err error) {
		if err != nil {
			return
		}
		w.show(t)
		w.setFocus(h, paneLeft)
	})
}

// The person opens x.go (slow store), then z.go, then x.go again. z.go is
// ready first and is shown when x.go's newer request stalls ("a request
// that cannot make progress"), superseding the first x.go request only.
// The second x.go request is the newest and nothing supersedes it: when
// x.go lands with no input since, it is shown over z.go ("so it still
// wins"). be-flake's letGo on the first, superseded request's continuation
// closes the document they share before the second one's continuation
// runs, and the newest request lands nowhere.
func TestZZRev2FlakePersonNewestReopenLostToLetGo(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "x.go": "x\n", "z.go": "z\n"})
	// R96: z.go is shown when it lands (no stall needed); x.go's landing
	// makes the first request a tab only and shows the newest
	gx := g.gate(filepath.Join(w.cfg.Root, "x.go"))
	personOpen(w, s.h, "x.go") // 1: superseded by z.go
	personOpen(w, s.h, "z.go") // 2
	personOpen(w, s.h, "x.go") // 3: the newest, joins 1's read
	s.readsEntered(g, w.cfg.Root, []string{"x.go"})
	s.until("z.go shown at the stall", func() bool { return w.cur.path == "z.go" })
	close(gx)
	s.settle()
	s.landed()
	s.settle()
	if w.cur.path != "x.go" {
		st, _ := w.FileState("x.go")
		t.Fatalf("the newest request (x.go) was never superseded, yet %s is shown and x.go is %q (tabs %q)", w.cur.path, st, stripNames(w))
	}
}

// R82 "order fixed", with the arrival be-flake defines (DECISIONS: "the
// moment it takes its place in the order of opens: Open (and keys, jumps)
// on the UI goroutine"): the person opens x.go, then a host opens y.go on
// a slow store. x.go is shown at y.go's stall, y.go over it when it lands
// (no input). Both are tabs; the strip must be in the order they were
// asked. be-flake puts the host's tab at its request's place and the
// person's at the moment it is shown, which is after y.go's place: the
// strip reads y.go x.go.
func TestZZRev2FlakeMixedPersonHostOrderSwaps(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "x.go": "x\n", "y.go": "y\n"})
	// R96: x.go is shown when it lands (no stall needed), y.go over it
	gy := g.gate(filepath.Join(w.cfg.Root, "y.go"))
	personOpen(w, s.h, "x.go")
	if err := w.Open(s.h, "y.go", nil); err != nil {
		t.Fatal(err)
	}
	s.readsEntered(g, w.cfg.Root, []string{"y.go"})
	s.until("x.go shown at the stall", func() bool { return w.cur.path == "x.go" })
	close(gy)
	s.settle()
	s.landed()
	s.settle()
	if got := stripNames(w); got != "a.go x.go y.go" {
		t.Fatalf("x.go asked before y.go, strip %q (shown %s)", got, w.cur.path)
	}
}

// Ruling 1: "a file not on disk gets no tab", in every phase. be-flake's
// own test checks the phase before the request names its file (adopt
// with exist). Here a host's Open (embed's hook path: Workspace.Open) of a
// file not on disk is superseded while its read is under way: the read
// was started by the request itself (exist false), adopt joins it, and
// whatever the read installs for a missing file becomes a tab.
func TestZZRev2FlakeMissingFileSupersededDuringReadIsATab(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c\n"})
	gm := g.gate(filepath.Join(w.cfg.Root, "gone.go"))
	if err := w.Open(s.h, "gone.go", nil); err != nil {
		t.Fatal(err)
	}
	s.readsEntered(g, w.cfg.Root, []string{"gone.go"})
	showNow(s, "c.go")
	close(gm)
	s.settle()
	s.landed()
	s.settle()
	if st, _ := w.FileState("gone.go"); st == "tab" {
		t.Fatalf("a file not on disk, its host open superseded during the read, is a tab: %q", stripNames(w))
	}
}

// The same through Opening (control socket, embed Editor.Open): Want, the
// read held, a newer file shown, then the read answers "not there".
func TestZZRev2FlakeMissingFileOpeningSupersededDuringRead(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c\n"})
	gm := g.gate(filepath.Join(w.cfg.Root, "gone.go"))
	o, err := w.Want("gone.go")
	if err != nil {
		t.Fatal(err)
	}
	defer o.End()
	done := make(chan error, 1)
	go func() { done <- o.Load(context.Background()) }()
	s.readsEntered(g, w.cfg.Root, []string{"gone.go"})
	showNow(s, "c.go")
	close(gm)
	if err := s.pumpUntil(done); err != nil {
		t.Logf("Load: %v", err)
	} else if err := o.Show(s.h, nil); err != nil {
		t.Logf("Show: %v", err) // R96: overtaken, it ends as a tab only, never on a file not on disk
	}
	s.settle()
	s.landed()
	s.settle()
	if st, _ := w.FileState("gone.go"); st == "tab" {
		t.Fatalf("a file not on disk, its Opening superseded during the read, is a tab: %q", stripNames(w))
	}
}
