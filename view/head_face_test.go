package view

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// faceShaper tells faces apart: the code face ("Mono") is 9 px a rune, any
// other 6 px; ascent and descent grow with the size and differ by family,
// so words centred each by their own face would not share a baseline.
type faceShaper struct{}

func (faceShaper) FontMetrics(f port.FontSpec) port.Metrics {
	if strings.Contains(f.Family, "Mono") {
		return port.Metrics{Ascent: f.Size, Descent: f.Size / 4}
	}
	return port.Metrics{Ascent: f.Size * 0.8, Descent: f.Size / 3}
}

func (s faceShaper) ShapeLine(t string, runs []port.FontRun) *port.ShapedLine {
	var f port.FontSpec
	if len(runs) > 0 {
		f = runs[0].Font
	}
	w := float32(6)
	if strings.Contains(f.Family, "Mono") {
		w = 9
	}
	l := &port.ShapedLine{Text: t, Metrics: s.FontMetrics(f)}
	x := float32(0)
	for i, r := range t {
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(i), Len: int32(utf8.RuneLen(r)), X: x, Adv: w})
		x += w
	}
	l.Width = x
	return l
}

// headFaceList paints items at width w in a theme whose code face is
// "Go Mono" at size and returns the list and what it painted.
func headFaceList(t *testing.T, w, size float32, items ...Item) (*List, *recCanvas) {
	t.Helper()
	l := NewList(&lazyPerfSource{items: items}, port.FontSpec{Size: size})
	t.Cleanup(l.Close)
	l.SetTheme(Theme{Code: port.FontSpec{Family: "Go Mono", Weight: 400, Size: size}})
	c := &recCanvas{}
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC), Size: port.Point{X: w, Y: 400}, Scale: 1}, c, faceShaper{})
	return l, c
}

// An item's place is set in the code face at the code's size, its counts
// and tags in the interface face; a file's place keeps the interface face;
// the words of a head row sit on one baseline; at a larger code size the
// place grows with it.
func TestItemPlaceInCodeFace(t *testing.T) {
	item := Item{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{
		{Role: CellMark}, {Role: CellPlace, Text: "func ChangedLines"}, {Role: CellAdded, Text: "+13"},
		{Role: CellSuspicion, Text: "new public name"}}}}
	file := Item{ID: 2, Kind: Header, Head: &HeadRow{Kind: HeadFile, Cells: []HeadCell{
		{Role: CellPath, Text: "a.go"}, {Role: CellPlace, Text: "lines 1-2"}}}}
	for _, size := range []float32{13, 15} {
		l, c := headFaceList(t, 800, size, item, file)
		if f, _ := l.Style.cellFont(HeadItem, CellPlace); f != l.Theme.Code {
			t.Errorf("size %v: an item's place is in %+v, want the code face %+v", size, f, l.Theme.Code)
		}
		if f, _ := l.Style.cellFont(HeadItem, CellAdded); strings.Contains(f.Family, "Mono") || f.Size > l.Theme.UI(StepSmall, 600).Size {
			t.Errorf("size %v: an item's count is in %+v, want the interface face, small", size, f)
		}
		if f, _ := l.Style.cellFont(HeadFile, CellPlace); strings.Contains(f.Family, "Mono") {
			t.Errorf("size %v: a file's place is in %+v, want the interface face", size, f)
		}
		hl := l.layHead(item)
		if pl := pieceOf(hl, 1); len(pl) != 1 || pl[0].w != 9*float32(len("func ChangedLines")) {
			t.Errorf("size %v: place %+v, want measured in the code face (9 px a rune)", size, pl)
		}
		if hl.rows != 1 {
			t.Errorf("size %v: the item head takes %d rows at 800, want 1", size, hl.rows)
		}
		base := map[string]float32{}
		for _, g := range c.glyphs {
			base[g.text] = g.origin.Y
		}
		want, ok := base["func ChangedLines"]
		if !ok {
			t.Fatalf("size %v: the place was not painted: %v", size, base)
		}
		for _, w := range []string{"+13", "new public name"} {
			if y, ok := base[w]; !ok || y != want {
				t.Errorf("size %v: %q on baseline %v (painted %v), want the place's %v", size, w, y, ok, want)
			}
		}
		if base["a.go"] != base["lines 1-2"] {
			t.Errorf("size %v: a file head's words on baselines %v and %v, want one", size, base["a.go"], base["lines 1-2"])
		}
	}
}

// At a narrow width the item's place stays on one row, cut at the row's
// end by the code face's measure, with the "…" painted.
func TestItemPlaceCutInCodeFace(t *testing.T) {
	const place = "func (it *Item) ChangedLinesSinceTheBase"
	item := Item{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{
		{Role: CellMark}, {Role: CellPlace, Text: place}, {Role: CellAdded, Text: "+13"}}}}
	l, c := headFaceList(t, 220, 13, item)
	hl := l.layHead(item)
	pl := pieceOf(hl, 1)
	if len(pl) != 1 || pl[0].row != 0 || pl[0].w >= 9*float32(len(place)) || pl[0].x+pl[0].w > pl[0].end || !hl.cut {
		t.Fatalf("place %+v, cut %v; want one piece on row 0, cut at its end", pl, hl.cut)
	}
	var shown string
	for _, g := range c.glyphs {
		if strings.HasPrefix(g.text, "func (") {
			shown = g.text
		}
	}
	if !strings.HasSuffix(shown, "…") || 9*float32(utf8.RuneCountInString(shown)) > pl[0].w {
		t.Errorf("painted %q in %v px; want a prefix with \"…\" no wider than its room in the code face", shown, pl[0].w)
	}
}
