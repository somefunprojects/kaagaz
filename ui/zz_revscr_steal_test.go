package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Must still be true: the breadcrumb dropdown hangs over the file pane and
// a press on a row chooses it. A row as wide as the pane reaches into the
// file pane's 16 px lane zone (the dropdown is placed up to Unit from the
// title's right end, crumbs.go paintDrop), and pressLane (frame.go) runs
// before the dropdown's press: a press on the row's right end scrolls the
// file, or does nothing, and the row is not chosen.
func TestZZRevscrDropdownRowRightEndIsTheDropdowns(t *testing.T) {
	dir := strings.Repeat("a_very_long_directory_name_", 6)
	w, s, _ := newCrumbs(t, true, "", "pkg/a.go", "pkg/a.go", "pkg/"+dir+"/x.go")
	s.size = port.Point{X: 900, Y: 500}
	s.settle()
	s.pressCrumb("pkg")
	if !w.dropdown.open() {
		t.Fatal("premise: no dropdown")
	}
	s.frame()
	f, box := w.fileRect(), w.lay.dropR
	if box.Max.X < f.Max.X-laneZoneOf(w) {
		t.Fatalf("premise: the dropdown %v does not reach the lane zone of the file pane %v", box, f)
	}
	at := s.rowAt(dir + "/")
	at.X = box.Max.X - 4 // the row's right end, in the dropdown
	if !in(w.lay.dropRows, at) || !in(f, at) {
		t.Fatalf("premise: %v is not on a row %v over the file pane %v", at, w.lay.dropRows, f)
	}
	was := w.dropdown.dir
	s.click(at, 1)
	s.settle()
	if !w.dropdown.open() || w.dropdown.dir == was {
		t.Errorf("a press on the right end of the dropdown's row of a directory did not choose it (the file pane's lane took it): open %v, dir %q", w.dropdown.open(), w.dropdown.dir)
	}
}

func laneZoneOf(w *Workspace) float32 { return w.th.Space.Lane + w.th.Space.Unit }
