package ui

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// Reviewer (rev3-be-flake) attacks on be-flake 31b0d722: every open's tab
// at its request's arrival place (openTabAt, flight.order), against R82
// "order fixed" ("opens that arrive close together appear in the order the
// requests arrived") and the DECISIONS line "What drops a host's claim:
// esc (cancelled), its caller giving up (a ctx ended, End without a show)".

// A host asks for x.go (slow store), then y.go, then x.go again (an agent
// retrying `dt open x.go`). The first x.go request gives up (its caller's
// deadline: CodeBusy) after the retry joined the read. The x.go request
// that stands arrived after y.go's, so its tab belongs after y.go. The
// flight keeps the place of the earliest requester ever joined
// (fetchAt: n < f.order), given up or not, and the tab lands at that
// ghost place: x.go left of y.go.
func TestZZRev3FlakeGivenUpRequestLeavesGhostPlace(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "x.go": "x\n", "y.go": "y\n"})
	xname := filepath.Join(w.cfg.Root, "x.go")
	gx := g.gate(xname)

	load := func(o *Opening, ctx context.Context) chan error {
		done := make(chan error, 1)
		go func() { done <- o.Load(ctx) }()
		return done
	}

	ctx1, giveUp := context.WithCancel(context.Background())
	defer giveUp()
	o1, err := w.Want("x.go")
	if err != nil {
		t.Fatal(err)
	}
	defer o1.End()
	d1 := load(o1, ctx1)
	g.waitEntered(t, xname)

	o2, err := w.Want("y.go")
	if err != nil {
		t.Fatal(err)
	}
	defer o2.End()
	d2 := load(o2, context.Background())
	s.until("y.go a tab", func() bool { st, _ := w.FileState("y.go"); return st == "tab" })

	o3, err := w.Want("x.go") // the retry: joins the read under way
	if err != nil {
		t.Fatal(err)
	}
	defer o3.End()
	d3 := load(o3, context.Background())
	s.until("the retry to join the read", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		f := w.flights["x.go"]
		return f != nil && f.want == 2
	})

	giveUp() // the first x.go request's caller gives up
	if err := s.pumpUntil(d1); !errors.Is(err, context.Canceled) {
		t.Fatalf("the given-up request's Load: %v", err)
	}
	close(gx)
	if err := s.pumpUntil(d3); err != nil {
		t.Fatalf("the retry's Load: %v", err)
	}
	if err := o3.Show(s.h, nil); err != nil {
		t.Fatalf("the retry's Show: %v", err)
	}
	_ = s.pumpUntil(d2)
	s.settle()
	s.landed()
	s.settle()
	if got := stripNames(w); got != "a.go y.go x.go" {
		t.Fatalf("y.go asked before the x.go request that stands (the earlier one gave up), strip %q", got)
	}
}

// editor's ruling for quick open (ui/DECISIONS.md on editor, "One way to
// open", manager 2026-11-23; editor's TestQuickOpenRefusalIsItsOwn): the
// refusal of a gone file is quick open's only; "every other route (dt
// open, a host's Workspace.Open, cmd-click, crumbs) opens a missing path
// as a new empty file, as before". be-flake makes a host's read of a file
// not on disk install nothing in every phase, the not-superseded one too
// (flight.exist), so Workspace.Open of a new path now fails with "file does
// not exist" and the pane stays on a.go. Merged into editor, its own test
// fails the same way. The manager's ruling 1 ("a file not on disk gets no
// tab") was about a superseded host open.
func TestZZRev3FlakeHostOpenOfNewPathIsANewFile(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "x\n"}, "a.go", nil)
	if err := w.Open(s.h, "new.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.cur.path != "new.go" || w.Text() != "" || w.fileTab(w.cur) == nil {
		t.Fatalf("host open of a new path, not superseded: shown %s text %q open %v msg %q", w.cur.path, w.Text(), w.fileTab(w.cur) != nil, w.Message())
	}
}
