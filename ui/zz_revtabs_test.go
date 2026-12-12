package ui

import (
	"strings"
	"testing"
)

// Review of R82 (real tabs), fresh reviewer. Failing tests only.

// BIG (promise 6, a tab unreachable). The arrows scroll the strip. Every tab must come into view by
// the arrows alone, the current one staying shown; a long current name may
// not leave the others behind arrows that never show them.
func TestZZRevTabsArrowsReachEveryTab(t *testing.T) {
	names := []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go", "g.go",
		"a_very_long_file_name_that_the_person_keeps_open_all_day.go"}
	w, s := newTabs(t, names...)
	for _, n := range names[1:] {
		s.open(n)
	}
	for _, width := range []float32{640, 480, 320} {
		s.size.X = width
		s.settle()
		seen := map[string]bool{}
		look := func() {
			for _, p := range w.lay.strips[0].tabStrip.Tabs {
				seen[w.lay.strips[0].tabsOf[p.Of].file.path] = true
			}
		}
		for range 20 {
			look()
			if !w.lay.strips[0].tabStrip.Prev.On {
				break
			}
			s.click(s.at(w.lay.strips[0].tabStrip.Prev.Piece), 1)
			s.settle()
		}
		for range 20 {
			look()
			if !w.lay.strips[0].tabStrip.Next.On {
				break
			}
			s.click(s.at(w.lay.strips[0].tabStrip.Next.Piece), 1)
			s.settle()
		}
		look()
		for _, n := range names {
			if !seen[n] {
				t.Errorf("width %v: the arrows never show %s's tab (current %s; arrows %+v %+v)", width, n, w.cur.path, w.lay.strips[0].tabStrip.Prev, w.lay.strips[0].tabStrip.Next)
			}
		}
	}
}

// SMALL. Two files whose names look the same (é composed and decomposed, as a
// Mac and a Linux checkout write it) in different folders: their tabs must
// tell them apart, as two tabs of one name do.
func TestZZRevTabsLookAlikeNamesTellApart(t *testing.T) {
	got := tabNames([]*tab{{path: "x/café.go"}, {path: "y/café.go"}})
	if norm := func(s string) string { return strings.ReplaceAll(s, "é", "é") }; norm(got[0]) == norm(got[1]) {
		t.Errorf("two files, two tabs that read the same: %q and %q", got[0], got[1])
	}
}
