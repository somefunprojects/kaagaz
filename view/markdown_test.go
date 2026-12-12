package view

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

// R83: markdown is styled where it is edited; every byte stays where it is.

func mdHarness(t testing.TB, text string) *harness {
	x := newHarnessDoc(t, func(o buffer.Options) *Document {
		d := NewDocument(text, o)
		d.Path = "notes.md"
		return d
	})
	x.ed.Markdown, x.ed.Wrap = true, true
	x.frame()
	return x
}

// kind is the block kind of line i as the editor last styled it.
func (x *harness) kind(i int) mdstyle.Kind {
	x.frame()
	x.ed.Doc.md.Update(x.ed.snap)
	return x.ed.Doc.md.Line(i).Kind
}

// face is the style and face of byte col of line i.
func (x *harness) face(i, col int) (Style, port.FontSpec) {
	x.frame()
	ll := x.ed.layout(i)
	st := StyleText
	for _, r := range ll.Runs {
		if c := r.Base + r.From; col >= c && col < r.Base+r.To {
			st = r.Style
		}
	}
	f := x.ed.Font
	if m := x.ed.mdOf(i); m != nil {
		for _, sp := range m.spans {
			if col >= sp.From && col < sp.To {
				f = mdFont(f, sp.Face)
			}
		}
	}
	return st, f
}

func (x *harness) goTo(off int) { x.setSel(0, selection.Caret(off)) }

func TestMdStylesWithoutMovingAByte(t *testing.T) {
	src := "# Head *it*\n\nSome **bold** and `code` and [a link](u).\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```go\nfunc **x**\n```\n"
	x := mdHarness(t, src)
	if x.text() != src {
		t.Fatal("the text changed")
	}
	for _, c := range []struct {
		line, col int
		st        Style
		bold      bool
	}{{0, 0, StyleMarkup, false}, {0, 2, StyleText, true}, {2, 7, StyleText, true}, {2, 5, StyleMarkup, false},
		{2, 20, StyleCode, false}, {2, 32, StyleLink, false}, {4, 2, StyleText, true}, {4, 0, StyleMarkup, false},
		{6, 2, StyleText, false}, {9, 6, StyleCode, false}, {8, 0, StyleMarkup, false}} {
		st, f := x.face(c.line, c.col)
		if st != c.st || (f.Weight >= 600) != c.bold {
			t.Errorf("line %d col %d: style %d weight %d, want %d bold %v", c.line+1, c.col, st, f.Weight, c.st, c.bold)
		}
	}
	// every byte is laid out once, in order, and the caret stands where it
	// does in the same text unstyled
	plain := newHarness(t, src)
	for i := range x.ed.text.LineCount() {
		ll, pl := x.ed.layout(i), plain.ed.layout(i)
		if ll.Len != pl.Len || len(ll.Clusters) != len(pl.Clusters) {
			t.Fatalf("line %d: %d bytes in %d clusters, plain %d in %d", i+1, ll.Len, len(ll.Clusters), pl.Len, len(pl.Clusters))
		}
		for col := 0; col <= ll.Len; col++ {
			if ll.CaretX(col) != pl.CaretX(col) {
				t.Fatalf("line %d col %d: caret at %v, plain %v", i+1, col, ll.CaretX(col), pl.CaretX(col))
			}
		}
	}
	x.ed.Doc.Path = "notes.txt" // a rename away from .md ends the styling
	if st, f := x.face(2, 7); st != StyleText || f.Weight >= 600 {
		t.Error("a .txt file is styled")
	}
	g := newHarness(t, "**not markdown**\n")
	g.ed.Markdown = true
	if st, _ := g.face(0, 0); st != StyleText && st != StylePunct {
		t.Errorf("a document with no path is styled as markdown: %d", st)
	}
}

func TestMdSetextUnderlineRestylesTheLineAbove(t *testing.T) {
	x := mdHarness(t, "A title\nsecond line\n\nend\n")
	x.goTo(len("A title\nsecond line"))
	x.typ("\n===")
	if x.kind(0) != mdstyle.Heading || x.kind(1) != mdstyle.Heading {
		t.Fatalf("=== under a paragraph: lines are %d %d, want headings", x.kind(0), x.kind(1))
	}
	if _, f := x.face(0, 2); f.Weight < 600 {
		t.Error("the heading above is not bold")
	}
	x.do("edit.undo")
	if x.kind(0) != mdstyle.Para {
		t.Errorf("after undo line 1 is %d, want a paragraph", x.kind(0))
	}
	x.do("edit.redo")
	if x.kind(0) != mdstyle.Heading {
		t.Errorf("after redo line 1 is %d, want a heading", x.kind(0))
	}
	for src, want := range map[string]mdstyle.Kind{"- item\n---\n": mdstyle.Rule, "text\n\n---\n": mdstyle.Rule, "text\n---\n": mdstyle.Underline} {
		y := mdHarness(t, src)
		if k := y.kind(strings.Count(src, "\n") - 1); k != want {
			t.Errorf("%q: --- is %d, want %d", src, k, want)
		}
	}
}

func TestMdContainersTabsCRLF(t *testing.T) {
	x := mdHarness(t, "> quoted\nlazy *it*\n\n- a\n  - b\n    c *d*\n-\ttab\n\tcont **x**\n")
	for i, k := range []mdstyle.Kind{mdstyle.Para, mdstyle.Para, mdstyle.Blank, mdstyle.Para, mdstyle.Para, mdstyle.Para, mdstyle.Para, mdstyle.Para} {
		if got := x.kind(i); got != k {
			t.Errorf("line %d: %d, want %d", i+1, got, k)
		}
	}
	if _, f := x.face(1, 6); !f.Italic {
		t.Error("the lazy line's emphasis is not italic")
	}
	if _, f := x.face(7, 8); f.Weight < 600 {
		t.Error("a tab-indented continuation is not styled")
	}
	c := mdHarness(t, "# h\r\n**b**\r\n```\r\ncode\r\n```\r\n")
	for i := range 5 { // the rope keeps "\r\n" out of a line: no \r is drawn, styled or hidden
		if n := c.ed.text.LineEnd(i) - c.ed.text.LineStart(i); c.ed.layout(i).Len != n || strings.Contains(c.ed.line(i), "\r") {
			t.Errorf("CRLF line %d: laid out %d bytes of %d", i+1, c.ed.layout(i).Len, n)
		}
	}
	if _, f := c.face(0, 2); f.Weight < 600 {
		t.Error("a CRLF heading is not bold")
	}
	if c.kind(3) != mdstyle.FenceBody || c.kind(4) != mdstyle.Fence {
		t.Error("CRLF fences")
	}
}

func TestMdNonASCIIAndRunsInsideRunes(t *testing.T) {
	src := "*שלום* `中文` 👩‍💻**x** **é**́x _a_̀\n"
	x := mdHarness(t, src)
	x.frame()
	ll := x.ed.layout(0)
	next := 0
	for _, c := range ll.Clusters {
		if int(c.Byte) != next {
			t.Fatalf("clusters skip from %d to %d", next, c.Byte)
		}
		next = int(c.Byte + c.Len)
	}
	if next != len(src)-1 {
		t.Fatalf("clusters end at %d of %d", next, len(src)-1)
	}
	for k := 1; k < len(ll.chunks); k++ { // no chunk starts inside a cluster
		at := 0
		for _, ch := range ll.chunks[:k] {
			at += len(ch.Text)
		}
		if !IsStop(src[:len(src)-1], at) {
			t.Errorf("a face change cuts a cluster at %d", at)
		}
	}
}

// A fence opened at the top of a 1 MB file restyles every line below it;
// closing it at the end restores them.
func TestMdFenceAtTopOfAMegabyte(t *testing.T) {
	src := strings.Repeat("Some prose with **bold**, `code` and [a link](u), hard wrapped at eighty.\n", (1<<20)/75)
	x := mdHarness(t, src)
	far := strings.Count(src, "\n") - 3
	x.goTo(0)
	x.typ("```\n")
	if x.kind(far+1) != mdstyle.FenceBody {
		t.Fatalf("the fence did not reach line %d", far+2)
	}
	x.goTo(x.ed.text.Len())
	x.typ("\n```\n")
	if k := x.kind(far + 1); k != mdstyle.FenceBody {
		t.Fatalf("inside the closed fence line %d is %d", far+2, k)
	}
	x.do("edit.undo")
	x.do("edit.undo")
	if x.kind(far+1) != mdstyle.Para {
		t.Fatalf("after undoing the fences line %d is %d", far+1, x.kind(far+1))
	}
}

// mdNotes is about n bytes of the fixed markdown in testdata/mdcorpus (the
// oracle module in mdstyle/oracle reads it too), repeated as needed.
func mdNotes(t testing.TB, n int) string {
	fs, _ := filepath.Glob("testdata/mdcorpus/*.md")
	var all []byte
	for _, f := range fs {
		c, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, c...)
	}
	if len(all) == 0 { // the loop below would never end
		t.Fatal("no markdown in view/testdata/mdcorpus: the test corpus is missing or empty")
	}
	var b strings.Builder
	for b.Len() < n-200 {
		b.Write(all[:min(len(all), n-b.Len())])
	}
	return b.String()
}

// What a keystroke costs, with the frame that paints it: the whole file is
// parsed again at each revision (R83(c)). Measured into DECISIONS.
func TestMdKeystrokeCost(t *testing.T) {
	loadbudget.Watch(t)
	mdNotes(t, 1<<10) // a missing corpus fails under -short too
	if testing.Short() {
		t.Skip("timing")
	}
	for _, n := range []int{50 << 10, 200 << 10, 1 << 20} {
		x := mdHarness(t, mdNotes(t, n))
		x.goTo(x.ed.text.Len() / 2)
		x.frame()
		var ds []time.Duration
		for range 200 {
			t0 := time.Now()
			x.typ("x")
			x.frame()
			ds = append(ds, time.Since(t0))
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		t.Logf("%d KB: keystroke and frame median %v, p99 %v", n>>10, ds[100], ds[197])
		if n == 200<<10 && ds[197] > loadbudget.Budget(16*time.Millisecond) {
			t.Errorf("200 KB: p99 %v is over a frame", ds[197])
		}
	}
}

// After any edits the styling is what opening the text afresh gives.
func TestMdAfterEditsAsAFreshOpen(t *testing.T) {
	x := mdHarness(t, "para **b** text\n\n- item\n  more\n\n> q\n| a | b |\n|---|---|\n| c | d |\n")
	for i, typ := range []string{"===", "\n", "```", "- ", "**", "\n\n", "|---|", "# ", "~~", "`"} {
		x.goTo((i * 7) % x.ed.text.Len())
		x.typ(typ)
		y := mdHarness(t, x.text())
		for l := range x.ed.text.LineCount() {
			a, b := x.ed.mdOf(l), y.ed.mdOf(l)
			if x.frame(); a == nil || b == nil || a.sig != b.sig {
				t.Fatalf("after typing %q, line %d is styled %+v, opened afresh %+v", typ, l+1, a, b)
			}
		}
	}
}

// An agent streams into the file above the person, who types: each frame
// stays within the budget.
func TestMdAgentStreamWhileTyping(t *testing.T) {
	loadbudget.Watch(t)
	x := mdHarness(t, strings.Repeat("para with **bold** text\n\n", 2000))
	x.goTo(x.ed.text.Len() - 1)
	x.frame()
	t0 := time.Now()
	for i := range 120 {
		if _, err := x.ed.AgentReplace(0, 0, "- agent line *"+string(rune('a'+i%26))+"*\n"); err != nil {
			t.Fatal(err)
		}
		x.typ("y")
		x.frame()
	}
	if el := time.Since(t0); el > loadbudget.Budget(2*time.Second) {
		t.Errorf("120 agent lines and keystrokes took %v", el)
	}
	if x.kind(0) != mdstyle.Para || x.kind(240) != mdstyle.Para {
		t.Error("the agent's lines are not styled")
	}
}

// A styled line is painted with its own bytes: what counts as seen and
// what a comment's painted-rows check compares are the file's text.
func TestMdPaintedRowsAreTheBytes(t *testing.T) {
	src := "# A heading\n\n| a **b** | c |\n|---|---|\n| x | y |\n\nSome **bold** text.\n"
	x := mdHarness(t, src)
	x.frame()
	_, lines := x.ed.PaintedRows()
	for _, p := range lines {
		ls, le := x.ed.text.LineStart(p.Line), x.ed.text.LineEnd(p.Line)
		// R115 restated on the R93 record (was PaintedLine.From, To, Cut):
		// every byte of the line, side to side
		if p.SeenFrom != 0 || p.SeenTo != le-ls || len(p.SeenMore) != 0 {
			t.Errorf("line %d seen %d..%d (more %v) of %d", p.Line+1, p.SeenFrom, p.SeenTo, p.SeenMore, le-ls)
		}
		if !x.ed.SeenAsIs(ls, le, false) {
			t.Errorf("line %d is not seen as is", p.Line+1)
		}
	}
}

// Sizes 10 to 32, a 320 px pane, a table row of 300 columns: the row
// wraps and every byte is still painted.
func TestMdSizesNarrowAndWideTable(t *testing.T) {
	row := "| " + strings.Repeat("cell ", 60) + "|"
	x := mdHarness(t, "| h | i |\n|---|---|\n"+row+"\n")
	for _, size := range []float32{10, 32} {
		th := x.ed.Theme
		th.Code.Size = size
		x.ed.SetTheme(th)
		x.frame()
		if _, f := x.face(0, 2); f.Size != size || f.Weight < 600 {
			t.Errorf("size %v: the header is %v at weight %d", size, f.Size, f.Weight)
		}
	}
	c := &recCanvas{}
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 320, Y: 600}, Scale: 2}, c, fakeShaper{W: testCW})
	if n := x.ed.ln(2).rows(); n < 5 {
		t.Errorf("a 300-column row takes %d rows at 320 px", n)
	}
}

// A multibuffer or review excerpt of a markdown file is styled from the
// file's whole structure (a fence opened above the window holds inside it),
// and paints every byte of its lines.
func TestMdExcerpt(t *testing.T) {
	text := "```\nfenced **not bold**\nstill code\n```\nafter **bold** words\n# Head\n" + strings.Repeat("word ", 40) + "\ntail\n"
	d := NewDocument(text, buffer.Options{})
	d.Path = "a.md"
	it, _ := excerptOf(t, 7, d, strings.Index(text, "still"), strings.Index(text, "tail"))
	x := newListHarness(t)
	x.l.Wrap = true // as the review and the multibuffer have it
	x.src.snap = &listSnap{items: []Item{it}}
	x.frame()
	ed := x.l.eds[7].ed
	if m := ed.mdOf(2); m == nil || m.spans[0].Style != mdstyle.Code {
		t.Fatalf("a line of the fence in the excerpt is not code: %+v", m)
	}
	if m := ed.mdOf(4); m == nil || len(m.spans) < 3 || m.spans[2].Face&mdstyle.Bold == 0 {
		t.Fatalf("bold in the excerpt is not bold: %+v", m)
	}
	_, lines := ed.PaintedRows() // R115 restated on the R93 record (was PaintedLine.From, To, Cut)
	for _, p := range lines {
		if n := ed.text.LineEnd(p.Line) - ed.text.LineStart(p.Line); p.SeenFrom != 0 || p.SeenTo != n || len(p.SeenMore) != 0 {
			t.Errorf("excerpt line %d seen %d..%d (more %v) of %d", p.Line+1, p.SeenFrom, p.SeenTo, p.SeenMore, n)
		}
	}
}
