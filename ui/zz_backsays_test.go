package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// A step that lands on a file says nothing new (its tab, crumbs and caret
// show it); at either end the strip says there is nothing further.
func TestBackSaysWhereItLanded(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(50)
	s.open("b.go")
	s.navGoto(120)
	w.say("before")
	s.back("b.go:1 file")
	s.back("a.go:50 file")
	if got := w.Message(); got != "before" {
		t.Fatalf("back to a file: %q", got)
	}
	s.back("a.go:1 file")
	s.back("a.go:1 file") // the oldest: nothing further
	if got := w.Message(); got != "no earlier place to go back to" {
		t.Fatalf("back at the oldest: %q", got)
	}
	s.forward("a.go:50 file")
	s.forward("b.go:1 file")
	s.forward("b.go:120 file")
	s.forward("b.go:120 file")
	if got := w.Message(); got != "no later place to go forward to" {
		t.Fatalf("forward at the newest: %q", got)
	}
}

// Back from a file entered from a tour names the tour; the
// title is the agent's text: escaped (bidi, control) and cut.
func TestBackSaysTourStop(t *testing.T) {
	for _, preset := range []Preset{PresetVSCode, PresetJetBrains} {
		x := newControlled(t)
		refsFiles(t, x)
		w, h := x.l.W, x.s.h
		setKeys(w, PresetKeymap(preset))
		long := "Why ‮evil‬ " + strings.Repeat("y", 300)
		req := tourOf(t, x, strings.Replace(tourText, "How c reaches d", long, 1))
		ctl := NewControl(w, wire.NewHub(nil))
		_, xs, err := ctl.checks().showTour(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.openTourAs(h, req.Title, req.Tour, xs, true, false); err != nil {
			t.Fatal(err)
		}
		x.s.settle()
		p := w.focusedResults()
		if p == nil || p.by != byTour {
			t.Fatal("no tour shown")
		}
		x.waitMB(t, "c line 7")
		if err := w.MultibufferGoTo(h, "c line 7"); err != nil {
			t.Fatal(err)
		}
		if !w.Run(h, CmdMbEnter) {
			t.Fatal("no enter")
		}
		x.s.until("entered", func() bool { x.s.frame(); return w.cur != nil && w.cur.path == "pkg/c.go" && w.Focus() == "file" })
		w.Run(h, CmdNavBack)
		x.s.settle()
		got := w.Message()
		t.Logf("%s: %q", preset, got)
		if !strings.HasPrefix(got, "back to tour: Why ") || !strings.HasSuffix(got, "…") {
			t.Fatalf("%s: back from the tour's file: %q", preset, got)
		}
		if strings.ContainsRune(got, '‮') || len(got) > 120 {
			t.Fatalf("%s: title not escaped or not cut: %q", preset, got)
		}
	}
}
