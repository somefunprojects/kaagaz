package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// fis11Review is the review of the files going from base to neu.
func fis11Review(t *testing.T, base, neu map[string]string) *reviewdoc.Doc {
	t.Helper()
	root := t.TempDir()
	for n, s := range base {
		if err := os.WriteFile(filepath.Join(root, n), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	baseID := gitCommitBase(t, root)
	for n, s := range neu {
		if err := os.WriteFile(filepath.Join(root, n), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

type fis11Pane struct {
	t     *testing.T
	src   *Source
	l     *view.List
	sf    *textsurface.Surface
	now   time.Time
	docs  map[string]*view.Document
	paths map[string]string
}

func (p *fis11Pane) frame() {
	p.now = p.now.Add(time.Second)
	p.sf.Frame(p.now) // R115: nothing is noted of what it painted
}

// build is what the pane does at a reload's build when the caret is in a
// text item (ui refreshCode, stepCode, patched): the reader's row goes
// into the options; nothing else is held (HoldItem is for a caret on a
// head only, HoldCaret for the warning row coming or going).
func (p *fis11Pane) build(rv *reviewdoc.Doc) {
	var o Options
	o.Reader, _ = p.l.ReaderRow()
	p.src.Update(rv, o)
}

func newFis11Pane(t *testing.T, files map[string]string, rv *reviewdoc.Doc, rows int) *fis11Pane {
	dir := t.TempDir()
	p := &fis11Pane{t: t, docs: map[string]*view.Document{}, paths: map[string]string{}, now: time.Unix(1_000_000, 0)}
	for n, s := range files {
		p.paths[n] = filepath.Join(dir, n)
		p.docs[n] = openFile(t, p.paths[n], s)
	}
	p.src = New(&memBuffers{docs: p.docs})
	t.Cleanup(p.src.Close)
	p.src.Update(rv, Options{})
	p.l = view.NewList(p.src, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	t.Cleanup(p.l.Close)
	p.sf = textsurface.New(p.l, textsurface.Options{Cols: 80, Rows: rows})
	p.sf.Send(port.FocusEvent{Focused: true})
	p.frame()
	return p
}

// caretAt puts the caret at the start of line of file n, with that line's
// excerpt scrolled to the top.
func (p *fis11Pane) caretAt(n string, line int) {
	t := p.t
	d := p.docs[n]
	id, ok := itemAtLine(p.src.Current(), d, line)
	if !ok {
		t.Fatalf("premise: no excerpt of %s holds line %d", n, line)
	}
	p.l.ScrollToItemAt(id, 0)
	p.frame()
	p.l.FocusItem(p.sf, id)
	p.frame()
	off := d.Buf.Snapshot().Text().LineStart(line)
	p.l.EditorOf(id).SelectRange(p.sf, off, off)
	p.frame()
	p.frame()
}

// TestFis11ReloadCaretRowAsThePaneHolds: the focused line stays on its
// screen row over a reload whose fresh build shows more lines above it,
// with only what the pane does at a reload (no HoldCaret, which the pane
// calls for the warning row only). Merge first, then build: the order the
// known open item does not cover.
func TestFis11ReloadCaretRowAsThePaneHolds(t *testing.T) {
	const n = 200
	at := map[int]string{20: "C020", 60: "C060", 100: "C100", 140: "C140"}
	base := fisLines(n, nil)
	v1 := fisLines(n, at)
	v2 := strings.Replace(v1, "l097\nl098\nl099\nC100\n", "l097\nNEW1\nNEW2\nNEW3\nl098\nl099\nC100\n", 1)
	rv2 := reviewOf(t, "a.txt", base, v2)
	p := newFis11Pane(t, map[string]string{"a.txt": v1}, reviewOf(t, "a.txt", base, v1), 16)
	p.caretAt("a.txt", 100)
	// scroll so the item's head is not at the top: the line C100 is mid-screen
	p.l.ScrollToItemAt(p.firstID(), 0)
	p.frame()
	row := gridRowOf(p.sf.Grid(), "C100")
	if row < 0 {
		p.caretAt("a.txt", 100)
		row = gridRowOf(p.sf.Grid(), "C100")
	}
	if row < 0 {
		t.Fatalf("premise: C100 not on screen:\n%s", p.sf.Dump())
	}
	writeAndReload(t, p.docs["a.txt"], p.paths["a.txt"], v2)
	p.frame()
	p.build(rv2)
	p.frame()
	p.frame()
	if r := gridRowOf(p.sf.Grid(), "C100"); r != row {
		t.Errorf("the caret's line C100 moved from row %d to %d:\n%s", row, r, p.sf.Dump())
	}
}

func (p *fis11Pane) firstID() view.ItemID {
	v := p.l.Visible()
	if len(v) == 0 {
		return 0
	}
	return v[0]
}

// TestFis11ReloadFileAboveScreen: the reader's caret is in b.txt; a.txt,
// above the screen, reloads and its fresh build is taller. The caret's
// line stays on its row.
func TestFis11ReloadFileAboveScreen(t *testing.T) {
	const n = 120
	at := map[int]string{30: "A030", 80: "A080"}
	bt := map[int]string{50: "B050", 90: "B090"}
	base := map[string]string{"a.txt": fisLines(n, nil), "b.txt": fisLines(n, nil)}
	v1 := map[string]string{"a.txt": fisLines(n, at), "b.txt": fisLines(n, bt)}
	a2 := fisLines(n, map[int]string{30: "A030", 31: "A031", 32: "A032", 80: "A080", 81: "A081", 82: "A082"})
	v2 := map[string]string{"a.txt": a2, "b.txt": v1["b.txt"]}
	p := newFis11Pane(t, v1, fis11Review(t, base, v1), 16)
	p.caretAt("b.txt", 90)
	row := gridRowOf(p.sf.Grid(), "B090")
	if row < 0 {
		t.Fatalf("premise: B090 not on screen:\n%s", p.sf.Dump())
	}
	writeAndReload(t, p.docs["a.txt"], p.paths["a.txt"], a2)
	p.frame()
	p.build(fis11Review(t, base, v2))
	p.frame()
	p.frame()
	if r := gridRowOf(p.sf.Grid(), "B090"); r != row {
		t.Errorf("the caret's line B090 moved from row %d to %d:\n%s", row, r, p.sf.Dump())
	}
}

// TestFis11TwoReloadsBeforeAPaint: two writes merge and two builds land
// with no frame between them; the excerpt is a fresh build's and the
// caret's line stays on its row.
func TestFis11TwoReloadsBeforeAPaint(t *testing.T) {
	const n = 200
	at := map[int]string{20: "C020", 100: "C100", 160: "C160"}
	base := fisLines(n, nil)
	v1 := fisLines(n, at)
	v2 := fisLines(n, map[int]string{20: "C020", 100: "C100", 101: "D101", 160: "C160"})
	v3 := fisLines(n, map[int]string{20: "C020", 98: "D098", 100: "C100", 101: "D101", 160: "C160"})
	p := newFis11Pane(t, map[string]string{"a.txt": v1}, reviewOf(t, "a.txt", base, v1), 16)
	p.caretAt("a.txt", 100)
	row := gridRowOf(p.sf.Grid(), "C100")
	if row < 0 {
		t.Fatalf("premise: C100 not on screen:\n%s", p.sf.Dump())
	}
	d := p.docs["a.txt"]
	writeAndReload(t, d, p.paths["a.txt"], v2)
	p.build(reviewOf(t, "a.txt", base, v2))
	writeAndReload(t, d, p.paths["a.txt"], v3)
	p.build(reviewOf(t, "a.txt", base, v3))
	p.frame()
	p.frame()
	vd := openFile(t, filepath.Join(t.TempDir(), "a.txt"), v3)
	fs := New(&memBuffers{docs: map[string]*view.Document{"a.txt": vd}})
	t.Cleanup(fs.Close)
	want := windowsOf(fs.Update(reviewOf(t, "a.txt", base, v3), Options{}), vd)
	if got := windowsOf(p.src.Current(), d); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("excerpts %v, a fresh build's %v", got, want)
	}
	if r := gridRowOf(p.sf.Grid(), "C100"); r != row {
		t.Errorf("the caret's line C100 moved from row %d to %d:\n%s", row, r, p.sf.Dump())
	}
}

// TestFis11ReloadDeletesFocusedLine: the write deletes the caret's line
// (and the lines just above it); the caret's excerpt stays on screen at
// its row: the line now at the caret is where C100 was, and the next
// changed line C140 does not jump up past it.
func TestFis11ReloadDeletesFocusedLine(t *testing.T) {
	const n = 200
	at := map[int]string{20: "C020", 100: "C100", 103: "C103", 160: "C160"}
	base := fisLines(n, nil)
	v1 := fisLines(n, at)
	v2 := strings.Replace(v1, "C100\nl101\n", "", 1)
	p := newFis11Pane(t, map[string]string{"a.txt": v1}, reviewOf(t, "a.txt", base, v1), 16)
	p.caretAt("a.txt", 100)
	row := gridRowOf(p.sf.Grid(), "C100")
	if row < 0 {
		t.Fatalf("premise: C100 not on screen:\n%s", p.sf.Dump())
	}
	writeAndReload(t, p.docs["a.txt"], p.paths["a.txt"], v2)
	p.frame()
	p.build(reviewOf(t, "a.txt", base, v2))
	p.frame()
	p.frame()
	if r := gridRowOf(p.sf.Grid(), "l102"); r < 0 || r > row+2 {
		t.Errorf("after the caret's line went, l102 (now at the caret, where C100 was at row %d) is at row %d:\n%s", row, r, p.sf.Dump())
	}
}

// TestFis11ReloadNoFocusKeepsFirstRow: nothing is focused; the reader
// scrolled so a line inside an excerpt is the first row. The write adds
// lines above it in the same excerpt; that line stays the first row.
func TestFis11ReloadNoFocusKeepsFirstRow(t *testing.T) {
	const n = 200
	at := map[int]string{20: "C020", 100: "C100", 101: "C101", 102: "C102", 103: "C103", 160: "C160"}
	base := fisLines(n, nil)
	v1 := fisLines(n, at)
	v2 := strings.Replace(v1, "l098\nl099\nC100\n", "l098\nNEW1\nNEW2\nl099\nC100\n", 1)
	p := newFis11Pane(t, map[string]string{"a.txt": v1}, reviewOf(t, "a.txt", base, v1), 16)
	id, ok := itemAtLine(p.src.Current(), p.docs["a.txt"], 100)
	if !ok {
		t.Fatal("premise: no excerpt at 100")
	}
	p.l.ScrollToItemAt(id, 0)
	p.frame()
	// scroll down until C102 is the top row
	for i := 0; i < 20 && !strings.Contains(p.sf.Grid().RowText(0), "C102"); i++ {
		p.sf.Send(port.ScrollEvent{Pos: port.Point{X: 10, Y: 100}, Delta: port.Point{Y: 18}, Precise: true})
		p.frame()
	}
	top := p.sf.Grid().RowText(0)
	if !strings.Contains(top, "C10") {
		t.Skipf("premise: could not scroll a line of the excerpt to the top:\n%s", p.sf.Dump())
	}
	want := strings.TrimSpace(top)
	writeAndReload(t, p.docs["a.txt"], p.paths["a.txt"], v2)
	p.frame()
	p.build(reviewOf(t, "a.txt", base, v2))
	p.frame()
	p.frame()
	if got := strings.TrimSpace(p.sf.Grid().RowText(0)); !strings.Contains(got, want[len(want)-4:]) {
		t.Errorf("the first row was %q, is %q after the reload:\n%s", want, got, p.sf.Dump())
	}
}

// TestFis11ReloadGrowsRemovedRowsAboveCaret: the write changes the line
// below the caret's, joining it to the caret's hunk: the hunk's removed
// rows, painted above the caret's line, grow by one. One reload, frames
// between. With hold, the pane holds the caret (HoldCaret) as
// TestReloadExcerptIsAFreshBuilds does; without, only what the pane does.
func TestFis11ReloadGrowsRemovedRowsAboveCaret(t *testing.T) {
	for _, hold := range []bool{false, true} {
		t.Run(fmt.Sprint("holdcaret=", hold), func(t *testing.T) {
			const n = 200
			base := fisLines(n, nil)
			v1 := fisLines(n, map[int]string{20: "C020", 100: "C100", 160: "C160"})
			v2 := fisLines(n, map[int]string{20: "C020", 100: "C100", 101: "D101", 160: "C160"})
			p := newFis11Pane(t, map[string]string{"a.txt": v1}, reviewOf(t, "a.txt", base, v1), 16)
			p.caretAt("a.txt", 100)
			row := gridRowOf(p.sf.Grid(), "C100")
			if row < 0 {
				t.Fatalf("premise: C100 not on screen:\n%s", p.sf.Dump())
			}
			writeAndReload(t, p.docs["a.txt"], p.paths["a.txt"], v2)
			p.frame()
			p.build(reviewOf(t, "a.txt", base, v2))
			if hold {
				p.l.HoldCaret()
			}
			p.frame()
			p.frame()
			if r := gridRowOf(p.sf.Grid(), "C100"); r != row {
				t.Errorf("the caret's line C100 moved from row %d to %d", row, r)
			}
		})
	}
}
