package view

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type countingShaper struct {
	inner fakeShaper
	calls int
}

func (s *countingShaper) FontMetrics(f port.FontSpec) port.Metrics {
	return s.inner.FontMetrics(f)
}

func (s *countingShaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	s.calls++
	return s.inner.ShapeLine(text, runs)
}

type lazyPerfSource struct {
	items []Item
}

func (s *lazyPerfSource) Snapshot() SourceSnapshot { return s }
func (s *lazyPerfSource) Len() int                 { return len(s.items) }
func (s *lazyPerfSource) Item(i int) Item          { return s.items[i] }

func TestListMassiveHeadersLazyLayoutAndLaneTicks(t *testing.T) {
	loadbudget.Watch(t)
	const nPairs = 10000
	items := make([]Item, 0, nPairs*2)
	materialized := 0
	for i := 0; i < nPairs; i++ {
		hid := ItemID(i*2 + 1)
		tid := ItemID(i*2 + 2)
		items = append(items, Item{
			ID:   hid,
			Kind: Header,
			Card: hid,
			Head: &HeadRow{
				Kind: HeadItem,
				Wrap: true,
				Cells: []HeadCell{
					{Role: CellMark, Mark: MarkOpen, Action: "mark"},
					{Role: CellPlace, Text: fmt.Sprintf("pkg/dir%d/file_%d.go func HandleRequest%d", i/100, i, i)},
					{Role: CellAdded, Text: "+5"},
					{Role: CellReason, Text: "exported function changed"},
				},
			},
		})
		idx := i
		ti := &TextItem{
			Locked: "read-only copy",
		}
		ti.EnsureDoc = func() *Document {
			materialized++
			doc := NewDocument(fmt.Sprintf("line %d a\nline %d b\nline %d c\n", idx, idx, idx), buffer.Options{})
			ti.Doc = doc
			return doc
		}
		items = append(items, Item{
			ID:       tid,
			Kind:     TextWindow,
			Card:     hid,
			EstLines: 3,
			Text:     ti,
		})
	}
	src := &lazyPerfSource{items: items}
	l := NewList(src, port.FontSpec{Size: 13})
	l.Wrap = true
	h := &nopHost{}
	sh := &countingShaper{inner: fakeShaper{W: 8}}
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

	t0 := time.Now()
	l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 800, Y: 600}, Scale: 1}, &recCanvas{}, sh)
	d1 := time.Since(t0)

	if sh.calls > 400 {
		t.Fatalf("Frame 1 shaped %d lines for %d headers; expected viewport-bounded shaping", sh.calls, nPairs)
	}
	if materialized == 0 || materialized > 40 {
		t.Fatalf("Frame 1 materialized %d lazy docs; expected viewport-bounded (1..40)", materialized)
	}
	if l.EditorsMade() == 0 || l.EditorsMade() > 40 {
		t.Fatalf("Frame 1 made %d editors; expected viewport-bounded (1..40)", l.EditorsMade())
	}
	if d1 > loadbudget.Budget(200*time.Millisecond) {
		t.Fatalf("Frame 1 took %v, too slow", d1)
	}

	// Steady-state frames should stay fast and not materialize off-screen docs.
	matBefore := materialized
	for f := 0; f < 5; f++ {
		now = now.Add(16 * time.Millisecond)
		tf := time.Now()
		l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 800, Y: 600}, Scale: 1}, &recCanvas{}, sh)
		df := time.Since(tf)
		if df > loadbudget.Budget(100*time.Millisecond) {
			t.Fatalf("steady frame %d took %v, too slow", f, df)
		}
	}
	if materialized != matBefore {
		t.Fatalf("steady frames materialized %d extra docs", materialized-matBefore)
	}

	// Jump deep into the list to a lazy copy item and verify it materializes on demand.
	targetIdx := 7500*2 + 1
	targetID := items[targetIdx].ID
	if items[targetIdx].Text.Doc != nil {
		t.Fatal("target lazy doc should still be nil before scrolling to it")
	}
	l.ScrollToItem(targetID)
	now = now.Add(16 * time.Millisecond)
	l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 800, Y: 600}, Scale: 1}, &recCanvas{}, sh)
	if items[targetIdx].Text.Doc == nil {
		t.Fatal("target lazy doc was not materialized after scrolling into view")
	}
	if l.EditorsMade() > 80 {
		t.Fatalf("after jump, EditorsMade = %d; expected bounded", l.EditorsMade())
	}
}

func TestListWrappedHeaderFirstFrameNoOverlap(t *testing.T) {
	items := []Item{
		{
			ID:   1,
			Kind: Header,
			Head: &HeadRow{
				Kind: HeadItem,
				Wrap: true,
				Cells: []HeadCell{
					{Role: CellDim, Text: "very long header text that must wrap onto multiple rows at narrow width"},
				},
			},
		},
		{
			ID:   2,
			Kind: Header,
			Head: &HeadRow{
				Kind:  HeadNotice,
				Wrap:  true,
				Cells: []HeadCell{{Role: CellDim, Text: "second header row"}},
			},
		},
	}
	src := &lazyPerfSource{items: items}
	l := NewList(src, port.FontSpec{Size: 13})
	h := &nopHost{}
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 160, Y: 400}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	if len(l.vis) < 2 {
		t.Fatalf("expected 2 visible items, got %d", len(l.vis))
	}
	if l.vis[0].rows < 2 {
		t.Fatalf("expected first header to wrap to >=2 rows at width 160, got %d", l.vis[0].rows)
	}
	if l.vis[1].top < l.vis[0].top+l.vis[0].h-0.5 {
		t.Fatalf("wrapped header overlapped second item on Frame 1: vis[0]=(top=%v h=%v rows=%d) vis[1]=(top=%v)",
			l.vis[0].top, l.vis[0].h, l.vis[0].rows, l.vis[1].top)
	}
}
