package view

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// sizeShaper measures every face by its size (half an em a rune, a mono
// face 0.6), so a row's wrap and height show which face measured it.
type sizeShaper struct{}

func (sizeShaper) FontMetrics(f port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: f.Size * 0.8, Descent: f.Size * 0.25}
}

func (s sizeShaper) ShapeLine(t string, runs []port.FontRun) *port.ShapedLine {
	var f port.FontSpec
	if len(runs) > 0 {
		f = runs[0].Font
	}
	adv := f.Size * 0.5
	if strings.Contains(f.Family, "Mono") {
		adv = f.Size * 0.6
	}
	l := &port.ShapedLine{Text: t, Metrics: s.FontMetrics(f)}
	x := float32(0)
	for i, r := range t {
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(i), Len: int32(utf8.RuneLen(r)), X: x, Adv: adv})
		x += adv
	}
	l.Width = x
	return l
}

const tourWordsChanged = "· code changed since this was written"

// tourWordsItems is a tour as ui/tour.go makes its rows: the title, a
// paragraph line, a stop's sentence row (with the changed mark), and the
// stop's file head under it.
func tourWordsItems(sentence string) []Item {
	return []Item{
		{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadLane, Wrap: true, Cells: []HeadCell{{Role: CellTitle, Text: "How a tour marks a stop"}}}},
		{ID: 2, Kind: Header, Head: &HeadRow{Kind: HeadNotice, Wrap: true, Cells: []HeadCell{{Role: CellWords, Text: "The answer, in one line."}}}},
		{ID: 3, Kind: Header, Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{
			{Role: CellDim, Text: "1 of 1"}, {Role: CellWords, Text: sentence}, {Role: CellDim, Text: tourWordsChanged}}}},
		{ID: 4, Kind: Header, Head: &HeadRow{Kind: HeadFile, Cells: []HeadCell{{Role: CellPath, Text: "tour.go"}}}},
	}
}

func tourWordsFrame(l *List, w float32, c *recCanvas) {
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC), Size: port.Point{X: w, Y: 2000}, Scale: 1}, c, sizeShaper{})
}

func tourWordsVis(t *testing.T, l *List, id ItemID) visItem {
	t.Helper()
	for _, v := range l.vis {
		if v.id == id {
			return v
		}
	}
	t.Fatalf("item %d not in view", id)
	return visItem{}
}

// A tour's words are the interface face at the code's size, follow that
// size when the person changes it, wrap whole at a narrow and a wide pane,
// and are measured with the face they are drawn in: the next item starts
// under the last wrapped row, a press on each row is that head's, and the
// changed mark is on it.
func TestTourWordsFaceWrapAndHits(t *testing.T) {
	sentence := strings.TrimSpace(strings.Repeat("word ", 80))
	if n := len(strings.Fields(sentence)); n != 80 {
		t.Fatal(n)
	}
	items := tourWordsItems(sentence)
	l := NewList(&lazyPerfSource{items: items}, port.FontSpec{Family: "Go Mono", Size: 13})
	defer l.Close()
	for _, size := range []float32{13, 17} { // 17: the person made the code bigger with the tour open
		l.SetTheme(Theme{Code: port.FontSpec{Family: "Go Mono", Weight: 400, Size: size}})
		st := &l.Style
		want := port.FontSpec{Family: l.Theme.UI(StepUI, 400).Family, Weight: 400, Size: size}
		if st.WordsFont != want {
			t.Fatalf("size %v: WordsFont %+v, want %+v", size, st.WordsFont, want)
		}
		if f, _ := st.cellFont(HeadNotice, CellWords); f != want {
			t.Fatalf("size %v: a paragraph's words in %+v", size, f)
		}
		if f := st.rowFont(items[2].Head); f != want {
			t.Fatalf("size %v: the stop row's baseline face %+v", size, f)
		}
		for _, w := range []float32{200, 900} {
			c := &recCanvas{}
			tourWordsFrame(l, w, c)
			hl := l.layHead(items[2])
			var got, mark strings.Builder
			for _, p := range hl.pieces {
				if p.x+p.w > p.end+0.01 || p.end > w {
					t.Errorf("size %v w %v: piece %q at %v+%v past its end %v", size, w, p.text, p.x, p.w, p.end)
				}
				switch items[2].Head.Cells[p.cell].Role {
				case CellWords:
					got.WriteString(p.text)
					if mw := float32(utf8.RuneCountInString(p.text)) * size * 0.5; p.w != mw {
						t.Errorf("size %v w %v: piece %q is %v wide, want %v (the words face)", size, w, p.text, p.w, mw)
					}
				case CellDim:
					if p.cell == 2 {
						mark.WriteString(p.text)
					}
				}
			}
			if got.String() != sentence || hl.cut {
				t.Errorf("size %v w %v: cut %v, words shown %q", size, w, hl.cut, got.String())
			}
			if mark.String() != tourWordsChanged {
				t.Errorf("size %v w %v: the changed mark shows %q", size, w, mark.String())
			}
			// rows by the words face: no fewer than its width over the pane's
			roomRows := int(float32(utf8.RuneCountInString(sentence)) * size * 0.5 / w)
			if w == 200 && hl.rows < roomRows {
				t.Errorf("size %v: %d rows at 200, want at least %d", size, hl.rows, roomRows)
			}
			gap, h := st.headSize(HeadItem)
			if m := (sizeShaper{}).FontMetrics(st.WordsFont); m.Ascent+m.Descent > float32(h) {
				t.Errorf("size %v: the words face (%v) is taller than its row (%v)", size, m.Ascent+m.Descent, h)
			}
			v, next := tourWordsVis(t, l, 3), tourWordsVis(t, l, 4)
			if v.rows != hl.rows || v.h != float32(gap)+float32(hl.rows)*float32(h) || next.top != v.top+v.h {
				t.Errorf("size %v w %v: stop row %d rows h %v at %v, next at %v", size, w, v.rows, v.h, v.top, next.top)
			}
			for r := range hl.rows {
				y := v.top + float32(gap) + (float32(r)+0.5)*float32(h)
				if _, id, _ := l.headHitAt(port.Point{X: w / 2, Y: y}); id != 3 {
					t.Errorf("size %v w %v: a press on wrapped row %d is item %d's", size, w, r, id)
				}
			}
			// each piece is painted, in order, on its own row's band
			var gs []glyphCall
			for _, g := range c.glyphs {
				if strings.HasPrefix(g.text, "word") {
					gs = append(gs, g)
				}
			}
			k := 0
			for _, p := range hl.pieces {
				if items[2].Head.Cells[p.cell].Role != CellWords {
					continue
				}
				if k >= len(gs) || gs[k].text != p.text {
					t.Fatalf("size %v w %v: piece %d %q not painted as laid (%d painted)", size, w, k, p.text, len(gs))
				}
				top := v.top + float32(gap) + float32(p.row)*float32(h)
				if y := gs[k].origin.Y; y <= top || y > top+float32(h) {
					t.Errorf("size %v w %v: %q painted on baseline %v, its row is %v..%v", size, w, p.text, y, top, top+float32(h))
				}
				k++
			}
		}
	}
}

// Rows that hold no CellWords (the review pane's reasons, a results tab's
// heads and notices, a review order's notes) are laid out and painted the
// same whatever the words face is: the change reaches tours only.
func TestTourWordsOtherRowsUnchanged(t *testing.T) {
	note := "the request path starts here and the handler takes the lock before it reads the body"
	items := []Item{
		{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadFile, Cells: []HeadCell{{Role: CellDir, Text: "ui/"}, {Role: CellPath, Text: "tour.go"}, {Role: CellPlace, Text: "lines 1-9"}}}},
		{ID: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{
			{Role: CellMark}, {Role: CellPlace, Text: "func tourMarks"}, {Role: CellAdded, Text: "+3"},
			{Role: CellReason, Text: "a hint " + note}, {Role: CellSuspicion, Text: "new public name"}}}},
		{ID: 3, Kind: Header, Head: &HeadRow{Kind: HeadNotice, Wrap: true, Cells: []HeadCell{{Role: CellText, Text: "▸ 1"}, {Role: CellText, Text: note}}}},
		{ID: 4, Kind: Header, Head: &HeadRow{Kind: HeadNotice, Cells: []HeadCell{{Role: CellDim, Text: "3 references"}}}},
		{ID: 5, Kind: Header, Head: &HeadRow{Kind: HeadBanner, Wrap: true, Cells: []HeadCell{{Role: CellText, Text: note}}}},
	}
	run := func(odd bool) ([]headLay, []glyphCall, []visItem) {
		l := NewList(&lazyPerfSource{items: items}, port.FontSpec{Family: "Go Mono", Size: 13})
		defer l.Close()
		l.SetTheme(Theme{Code: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13}})
		if odd {
			l.Style.WordsFont = port.FontSpec{Family: "Odd", Weight: 900, Size: 40}
		}
		c := &recCanvas{}
		tourWordsFrame(l, 260, c)
		var hs []headLay
		for _, it := range items {
			hs = append(hs, *l.layHead(it))
		}
		return hs, c.glyphs, append([]visItem(nil), l.vis...)
	}
	h1, g1, v1 := run(false)
	h2, g2, v2 := run(true)
	if !reflect.DeepEqual(h1, h2) || !reflect.DeepEqual(g1, g2) || !reflect.DeepEqual(v1, v2) {
		t.Fatalf("rows with no CellWords changed with the words face:\n%+v\n%+v", h1, h2)
	}
	// and their faces are those editor had
	st := Theme{Code: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13}}.Resolve().ListStyle()
	th := Theme{Code: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13}}.Resolve()
	if f, _ := st.cellFont(HeadNotice, CellText); f != th.UI(StepSmall, 400) || st.ReasonFont != th.UI(StepSmall, 400) || st.rowFont(items[1].Head) != th.Code || st.rowFont(items[2].Head) != th.UI(StepSmall, 400) {
		t.Fatalf("faces of other rows moved: note %+v reason %+v", f, st.ReasonFont)
	}
}
