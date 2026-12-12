package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// A review item of a Markdown file (List.Tables, no Prose) shows a table as
// the box under its source when the item shows all of it and the review
// marks it in no part; any other table is its source, nothing said (front,
// 2026-12-10).

// mdRevText: a table on lines 2..5, text around it.
const mdRevText = "# Title\n\n| name | size |\n|---|---|\n| one | 1 |\n| two | 2 |\n\ntail 7\ntail 8\ntail 9\n"

// mdRevItem is what the item's hooks answer, changed by a test between frames.
type mdRevItem struct {
	win     Window
	decs    []decor.Span
	loading bool
	boxes   []Box
}

func mdRevList(t testing.TB, path, text string, tables bool, items ...*mdRevItem) (*listHarness, []*Document) {
	t.Helper()
	var its []Item
	var docs []*Document
	for k, st := range items {
		d := NewDocument(text, buffer.Options{})
		d.Path = path
		docs = append(docs, d)
		its = append(its, Item{ID: ItemID(10 + k), Kind: TextWindow, EstLines: 3, Text: &TextItem{Doc: d, Path: path,
			Window:  func(*buffer.Snapshot) (Window, bool) { return st.win, true },
			Decor:   func(_ *buffer.Snapshot, from, to int) []decor.Span { return st.decs },
			Loading: func(*buffer.Snapshot, int, int) bool { return st.loading },
		}})
	}
	src := &listSrc{snap: &listSnap{items: its}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Tables, l.Wrap = tables, true // the review wraps
	l.Boxes = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, float32) []Box {
		st := items[id-10]
		return func(*buffer.Snapshot, float32) []Box { return st.boxes }
	}
	x := &listHarness{t: t, l: l, src: src, h: &nopHost{}, now: time.Unix(1000, 0), W: 600, H: 4000}
	t.Cleanup(l.Close)
	x.frame()
	return x, docs
}

// gridKeys is the grid boxes and dim lines item id's editor holds.
func gridKeys(x *listHarness, id ItemID) []string {
	var out []string
	for _, b := range x.l.EditorOf(id).boxes {
		if strings.HasPrefix(b.Key, "mdgrid:") || strings.HasPrefix(b.Key, "mdnote:") {
			out = append(out, b.Key)
		}
	}
	return out
}

func wantGrid(t *testing.T, x *listHarness, id ItemID, want bool, what string) {
	t.Helper()
	x.l.Rewindow() // the window, as the review asks again when its blocks change
	x.frame()
	got := gridKeys(x, id)
	switch {
	case want && (len(got) != 1 || got[0] != "mdgrid:2"):
		t.Fatalf("%s: want the table's box, got %v", what, got)
	case !want && len(got) != 0:
		t.Fatalf("%s: want source only, nothing said; got %v", what, got)
	}
}

func lineSpan(d *Document, first, last int, s decor.Span) decor.Span {
	tx := d.Buf.Snapshot().Text()
	s.From, s.To = tx.LineStart(first), tx.LineEnd(last)
	return s
}

func TestMdReviewUntouchedTableShowsBox(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, _ := mdRevList(t, "notes/a.md", mdRevText, true, st)
	ed := x.l.EditorOf(10)
	wantGrid(t, x, 10, true, "unchanged table in context")
	if ed.Prose || ed.proseOn() {
		t.Fatal("a review item's editor turned Prose on")
	}
	if ed.gridShown(4) != nil {
		t.Fatal("a review item's table drawn in place")
	}
	// the item is as tall as its text and the box
	var bh float32
	for _, b := range ed.boxes {
		if b.Key == "mdgrid:2" {
			bh = b.Height
		}
	}
	if bh <= 0 || float32(ed.embedHeight().Px()) < 10*ed.lineH+bh-1 {
		t.Fatalf("box height %v, item %v px for 10 lines of %v", bh, ed.embedHeight().Px(), ed.lineH)
	}
}

func TestMdReviewNotMarkdownOrNotReview(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, _ := mdRevList(t, "a.go", mdRevText, true, st)
	wantGrid(t, x, 10, false, "a .go file")
	x, _ = mdRevList(t, "a.md", mdRevText, false, st) // a List the review did not set (mbcomments)
	wantGrid(t, x, 10, false, "List.Tables unset")
	x, _ = mdRevList(t, "", mdRevText, true, st) // a fresh past-cap copy: no Doc.Path
	wantGrid(t, x, 10, false, "no path")
}

func TestMdReviewBars(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, docs := mdRevList(t, "a.md", mdRevText, true, st)
	add := decor.Span{LineBg: 0x10203040, Bar: 0x102030ff, Tick: decor.TickChange}
	st.decs = []decor.Span{lineSpan(docs[0], 2, 5, add)}
	wantGrid(t, x, 10, true, "a wholly added table")
	st.decs = []decor.Span{lineSpan(docs[0], 0, 6, add)}
	wantGrid(t, x, 10, true, "bars past both ends")
	st.decs = []decor.Span{lineSpan(docs[0], 4, 4, add)}
	wantGrid(t, x, 10, false, "one changed row")
	st.decs = []decor.Span{lineSpan(docs[0], 0, 2, add)}
	wantGrid(t, x, 10, false, "bars over the header only")
	st.decs = []decor.Span{{From: docs[0].Buf.Snapshot().Text().LineStart(6), To: docs[0].Buf.Snapshot().Text().LineStart(6), Dot: 0x102030ff}}
	wantGrid(t, x, 10, false, "a dot under the last row (a row removed there)")
	// a comment's range on one row: its bar is no change, the box stays
	st.decs = []decor.Span{lineSpan(docs[0], 4, 4, decor.Span{Bg: 0x40404080, Bar: 0x102030ff})}
	wantGrid(t, x, 10, true, "a comment on one row")
	// a find hit on a cell: the box stays, the source shows the hit
	st.decs = []decor.Span{{From: docs[0].Buf.Snapshot().Text().LineStart(4) + 2, To: docs[0].Buf.Snapshot().Text().LineStart(4) + 5, Bg: 0x40404080, Tick: decor.TickFind}}
	wantGrid(t, x, 10, true, "a find hit on a cell")
	if x.l.EditorOf(10).gridShown(4) != nil {
		t.Fatal("find hit: the table's line drawn as a grid row")
	}
}

func TestMdReviewRemovedBlocks(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, _ := mdRevList(t, "a.md", mdRevText, true, st)
	wantGrid(t, x, 10, true, "premise")
	for _, line := range []int{2, 4, 5, 6} {
		st.win.Blocks = []RowBlock{{Key: 1<<40 + 3, Line: line, Lines: []string{"| gone | 0 |"}, BaseLine: 3}}
		wantGrid(t, x, 10, false, fmt.Sprintf("a removed block at line %d", line))
	}
	// the "⋯ N more removed lines" note at the line after
	st.win.Blocks = []RowBlock{{Key: 1<<41 + 3, Line: 6, Lines: []string{"⋯ 12 more removed lines"}, BaseLine: -1, Note: true}}
	wantGrid(t, x, 10, false, "a removed note at the line after")
	st.win.Blocks = []RowBlock{{Key: 1<<40 + 3, Line: 1, Lines: []string{"gone"}, BaseLine: 1}, {Key: 1<<40 + 9, Line: 7, Lines: []string{"gone"}, BaseLine: 9}}
	wantGrid(t, x, 10, true, "blocks above and two lines under")
}

func TestMdReviewWindowEdges(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 4}}
	x, _ := mdRevList(t, "a.md", mdRevText, true, st)
	wantGrid(t, x, 10, false, "the window ends inside the table")
	st.win = Window{First: 3, Last: 9}
	wantGrid(t, x, 10, false, "the window starts inside the table")
	st.win = Window{First: 2, Last: 5}
	wantGrid(t, x, 10, true, "Show more made it whole")
	st.win = Window{First: 2, Last: 5, Hide: true}
	wantGrid(t, x, 10, false, "a hidden window")
	st.win = Window{First: 2, Last: 4}
	wantGrid(t, x, 10, false, "Show less cut it again")
}

func TestMdReviewLoading(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}, loading: true}
	x, _ := mdRevList(t, "a.md", mdRevText, true, st)
	ed := x.l.EditorOf(10)
	wantGrid(t, x, 10, false, "loading")
	hLoad := ed.embedHeight()
	st.loading = false
	wantGrid(t, x, 10, true, "loaded")
	if ed.embedHeight() <= hLoad {
		t.Fatalf("the box did not add to the item's height: %v then %v", hLoad, ed.embedHeight())
	}
}

// A comment box on the table's last line: both kept, the pane's first.
func TestMdReviewCommentBoxOnTable(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, docs := mdRevList(t, "a.md", mdRevText, true, st)
	wantGrid(t, x, 10, true, "premise")
	ed := x.l.EditorOf(10)
	h0 := ed.embedHeight()
	st.boxes = []Box{{Key: "c:1", At: docs[0].Buf.Snapshot().Text().LineStart(5), Height: 40}}
	wantGrid(t, x, 10, true, "a comment box on the last row")
	var keys []string
	for _, b := range ed.boxes {
		keys = append(keys, b.Key)
	}
	if strings.Join(keys, " ") != "c:1 mdgrid:2" {
		t.Fatalf("boxes %v, want the comment then the grid", keys)
	}
	c, okc := ed.BoxRect("c:1")
	g, okg := ed.BoxRect("mdgrid:2")
	if !okc || !okg || c.Max.Y > g.Min.Y {
		t.Fatalf("painted comment box %v (%v), grid %v (%v): want the comment's first, the grid under it", c, okc, g, okg)
	}
	if d := ed.embedHeight() - h0; d != ToUnits(40) {
		t.Fatalf("the comment box added %v, want 40 px", d.Px())
	}
}

// R102: the items' grids share one budget a frame.
func TestMdReviewGridBudgetAcrossItems(t *testing.T) {
	var b strings.Builder
	b.WriteString("| a | b | c | d | e | f | g | h |\n|---|---|---|---|---|---|---|---|\n")
	for k := range 60 {
		fmt.Fprintf(&b, "| %d | x | x | x | x | x | x | x |\n", k)
	}
	text := b.String() // 61 rows of 8 cells: about 550 a table
	var items []*mdRevItem
	for range 8 {
		items = append(items, &mdRevItem{win: Window{First: 0, Last: 62}})
	}
	var its []Item
	src := &listSrc{snap: &listSnap{}}
	for k, st := range items {
		d := NewDocument(text, buffer.Options{})
		d.Path = "t.md"
		its = append(its, Item{ID: ItemID(10 + k), Kind: TextWindow, EstLines: 63, Text: &TextItem{Doc: d, Path: "t.md",
			Window: func(*buffer.Snapshot) (Window, bool) { return st.win, true }}})
	}
	src.snap.items = its
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Tables, l.Wrap = true, true
	t.Cleanup(l.Close)
	h := &nopHost{}
	boxes := 0
	for range 40 {
		h.invalidations = 0
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 2000, Y: 100000}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
		// the count of the frame just ended: the editors' own, as EndFrame cleared the cache's
		n := 0
		for _, le := range l.eds {
			if le.ed.grid.frame+1 == l.cache.frame {
				n += le.ed.grid.shaped
			}
		}
		if n > gridShapes {
			t.Fatalf("one frame laid out %d grid cells and lines across the items, budget %d", n, gridShapes)
		}
		boxes = 0
		for _, le := range l.eds {
			for _, bx := range le.ed.boxes {
				if strings.HasPrefix(bx.Key, "mdgrid:") {
					boxes++
				}
			}
		}
		if h.invalidations == 0 && boxes == len(items) {
			break
		}
	}
	if boxes != len(items) {
		t.Fatalf("%d of %d items show their table's box after 40 frames", boxes, len(items))
	}
}
