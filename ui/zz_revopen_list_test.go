package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (rev-find-2): quick open's list, by the paths a person uses.

// A click on the "N more" line opens nothing: it names no file. Here it
// opens a row that was never painted (the note keeps the last row's place).
func TestZZRevOpenClickOnMoreLineOpensNothing(t *testing.T) {
	files := map[string]string{"a.go": "x\n"}
	for i := range 300 {
		files[fmt.Sprintf("gen/f%03d.go", i)] = "x\n"
	}
	w, s := newQuick(t, files)
	s.quickOpen()
	s.typ("gen")
	s.frame()
	painted := strings.Join(s.c.texts, "|")
	if !strings.Contains(painted, "100 more") {
		t.Fatalf("no note painted: %q", painted)
	}
	r, rowH := w.lay.quick, w.th.Space.NoticeRow
	y := r.Max.Y - w.th.Space.Divider - rowH/2 // the note's row: the list's last
	s.click(port.Point{X: r.Min.X + 20, Y: y}, 1)
	s.settle()
	if w.inp == nil || w.cur.path != "a.go" {
		last := ""
		for _, x := range strings.Split(painted, "|") {
			if strings.HasPrefix(x, "f") && strings.HasSuffix(x, ".go") {
				last = x
			}
		}
		t.Fatalf("a click on %q: box open %v, shown %s; the last file row painted was %s", "100 more", w.inp != nil, w.cur.path, last)
	}
}

// A wheel over a list that fits whole scrolls nothing and leaves the
// selected row (what enter opens) where it was.
func TestZZRevOpenWheelOverShortListKeepsSelection(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	s.quickOpen()
	s.frame()
	if len(rows(w)) != len(quickFiles) {
		t.Fatalf("rows %v", rows(w))
	}
	before := selRow(w)
	r := w.lay.quick
	s.w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: r.Min.X + 20, Y: r.Min.Y + 5}, Delta: port.Point{Y: 3 * w.th.Space.NoticeRow}})
	s.frame()
	if selRow(w) != before {
		t.Fatalf("a wheel over a list that fits moved the selection %q -> %q", before, selRow(w))
	}
}

// The first frame after the query widens the list paints the rows it
// now has: the list's height is taken from the list for this text, not
// the last frame's.
func TestZZRevOpenListHeightFollowsTheTextInOneFrame(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	s.quickOpen()
	s.typ("zzz")
	s.frame()
	for range 3 {
		s.press(port.KeyBackspace, 0)
	}
	s.frame() // the one frame the key's invalidate buys
	var missing []string
	for _, p := range rows(w) {
		base := p[strings.LastIndexByte(p, '/')+1:]
		if !slices.Contains(s.c.texts, base) {
			missing = append(missing, base)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("after the query widened, one frame painted %v rows high, missing %v", w.lay.quick.Dy()/w.th.Space.NoticeRow, missing)
	}
}

// Ranking (promise 3): a consecutive match beats a scattered one in the
// same group and place (both in the base name).
func TestZZRevOpenConsecutiveBeatsScattered(t *testing.T) {
	w, s := newQuick(t, map[string]string{"z.go": "x\n", "ab_xb.go": "x\n", "a_b.go": "x\n"})
	s.quickOpen()
	s.typ("ab")
	if got := rows(w); len(got) < 2 || got[0] != "ab_xb.go" {
		t.Fatalf("\"ab\": %v, want ab_xb.go (\"ab\" in a row) before a_b.go", got)
	}
}
