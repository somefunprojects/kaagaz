package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Guard: the tour's late line reads Opening.Background, which keeps
// meaning "late" when the tour's first file ends in front (Kept): with no
// file open, a tour whose first file lands after the person used the
// screen is still late (Background true, no "Tour: …" word), as on editor.
func TestKeptTourFirstFileLateStaysLate(t *testing.T) {
	w, g, s := keptGatedEmptyWorkspace(t, map[string]string{"a.go": keptLines(10)})
	s.settle() // the empty pane up (topKnown, painted): a command on it is a use (emptyUp)
	ctl := NewControl(w, wire.NewHub(nil))
	ga := g.gate(w.cfg.Root + "/a.go")
	infos, errs := make(chan wire.ViewInfo, 1), make(chan error, 1)
	go func() {
		info, err := ctl.Show(context.Background(), wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "Kept Tour",
			Tour: []wire.TourPart{
				{Lines: []string{"Answer."}},
				{Text: "Stop one.", Stop: &wire.Ref{Path: w.cfg.Root + "/a.go", Lines: &wire.LineRange{From: 2, To: 3}}},
			},
		})
		infos <- info
		errs <- err
	}()
	g.waitEntered(t, w.cfg.Root+"/a.go")
	used := w.used.Load()
	w.Run(s.h, CmdToggleTabMarks)
	if w.used.Load() == used {
		t.Fatal("precondition: the command did not mark the screen in use")
	}
	close(ga)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	info := <-infos
	s.settle()
	if !info.Background {
		t.Fatalf("late tour answered %+v: want Background true (the tour is late)", info)
	}
	if strings.Contains(w.Message(), "Tour: Kept Tour") {
		t.Fatalf("strip %q: a late tour says it is shown", w.Message())
	}
	var tour *vtab
	for _, p := range w.results() {
		if p.title == "Kept Tour" && p.by == byTour {
			tour = w.resultsTab(p)
		}
	}
	if tour == nil {
		t.Fatal("no tab of the late tour")
	}
	if s := w.sideOf(w.whereIs(tour)); s == nil || s.cur == tour {
		t.Fatal("the late tour's tab is in front or in no side: want it behind a.go")
	}
	if w.Focus() != "file" || w.Summary().File != "a.go" {
		t.Fatalf("focus %q file %q: want a.go in front", w.Focus(), w.Summary().File)
	}
}
