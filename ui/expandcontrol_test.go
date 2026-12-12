package ui

import (
	"fmt"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// The expand control (the owner: "review doesn't have the show more lines
// thing?"): an excerpt short of its file carries ▲ in the gutter of its
// first row and ▼ in that of its last; a press is Show more lines above /
// below excerpt on that item.

// xcFile is a file of n numbered lines, "fn" changed to "now" on line at
// (from 1) in the second text.
func xcFile(n, at int) (base, now string) {
	var b, c strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "var v%d = %d\n", i, i)
		if i == at {
			fmt.Fprintf(&c, "var v%d = %d // now\n", i, i)
		} else {
			fmt.Fprintf(&c, "var v%d = %d\n", i, i)
		}
	}
	return "package demo\n\n" + b.String(), "package demo\n\n" + c.String()
}

// xcLoop is a review of one change at line at of a file of n lines (plus
// its package clause), the review shown.
func xcLoop(t *testing.T, n, at int) (*Loop, *surface) {
	t.Helper()
	base, now := xcFile(n, at)
	l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	s.until("the review", func() bool { return !l.W.Busy() && len(l.W.ReviewItems()) > 0 })
	s.frame()
	s.frame()
	if l.W.whereIs(l.W.reviewTab()) == noSide {
		t.Fatal("premise: the review is not shown")
	}
	return l, s
}

// xcItem is the first text item l painted, its first and last line, and
// where each is in the window (y of the line's first row).
type xcItem struct {
	id          view.ItemID
	first, last int
	y0, y1      float32
}

func xcItemOf(t *testing.T, l *view.List, body port.Rect) xcItem {
	t.Helper()
	for _, pi := range l.PaintedItems() {
		ed := l.EditorOf(pi.ID)
		vt, ok := l.TextOrigin(pi.ID)
		if pi.Head || ed == nil || !ok {
			continue
		}
		_, lines := ed.PaintedRows()
		if len(lines) == 0 {
			continue
		}
		a, b := lines[0], lines[len(lines)-1]
		return xcItem{pi.ID, a.Line, b.Line, body.Min.Y + vt + a.Y, body.Min.Y + vt + b.Y}
	}
	t.Fatal("premise: no text item painted")
	return xcItem{}
}

// xcAt is where l painted item id's control (above: ▲), in the window.
func xcAt(l *view.List, body port.Rect, id view.ItemID, above bool) (port.Point, bool) {
	p, ok := l.ExpandControl(id, above)
	return port.Point{X: body.Min.X + p.X, Y: body.Min.Y + p.Y}, ok
}

func reviewBody(w *Workspace) port.Rect { return w.bodyOf(w.whereIs(w.reviewTab())) }

// An item in the middle of its file has both; in the comment cell's left
// half, beside its first and last line; on it, the strip names the command
// and its key.
func TestExpandControlReview(t *testing.T) {
	l, s := xcLoop(t, 40, 20)
	w := l.W
	rl, body := w.ReviewList(), reviewBody(w)
	it := xcItemOf(t, rl, body)
	up, ok := xcAt(rl, body, it.id, true)
	if !ok {
		t.Fatalf("no ▲ on an item showing lines %d-%d of 42", it.first+1, it.last+1)
	}
	down, ok := xcAt(rl, body, it.id, false)
	if !ok {
		t.Fatal("no ▼")
	}
	ed := rl.EditorOf(it.id)
	_, lines := ed.PaintedRows()
	cell := lines[0].RowH // the comment cell is a row high and as wide
	if x := up.X - body.Min.X; x <= 0 || x >= cell/2 {
		t.Fatalf("▲ at x %v, not in the comment cell's left half [0, %v)", x, cell/2)
	}
	if up.Y < it.y0 || up.Y >= it.y0+cell {
		t.Fatalf("▲ at y %v, not on the first line's row [%v, %v)", up.Y, it.y0, it.y0+cell)
	}
	if down.Y < it.y1 || down.Y >= it.y1+cell {
		t.Fatalf("▼ at y %v, not on the last line's row [%v, %v)", down.Y, it.y1, it.y1+cell)
	}
	for _, c := range []struct {
		at  port.Point
		cmd string
	}{{up, CmdExcerptAbove}, {down, CmdExcerptBelow}} {
		move(s, c.at)
		n := it.first // the lines above (from 0, its first line is how many)
		if c.cmd == CmdExcerptBelow {
			n = 41 - it.last // 42 lines, the last from 0 is 41 (the empty one after it is none)
		}
		want := w.keyHint(c.cmd) + " " + commandTitle(c.cmd) + fmt.Sprintf(" · %d more", n)
		if hs := w.Hints(); len(hs) == 0 || hs[0] != want {
			t.Fatalf("pointer on the control: strip %q, want %q first", hs, want)
		}
		if u := rl.UnderAt(port.Point{X: c.at.X - body.Min.X, Y: c.at.Y - body.Min.Y}); u.Kind != view.UnderAction {
			t.Fatalf("under the control: %v, want an action (the hand)", u.Kind)
		}
	}
}

// A press on ▲ is the key: the item shows the lines the key would, and
// the line that was first stays where it was (the new ones come in above).
// Likewise ▼, its last line staying.
func TestExpandControlClickIsTheKey(t *testing.T) {
	for _, above := range []bool{true, false} {
		var got [2][2]int
		for k, how := range []string{"control", "key"} {
			l, s := xcLoop(t, 40, 20)
			w := l.W
			rl, body := w.ReviewList(), reviewBody(w)
			it := xcItemOf(t, rl, body)
			if how == "control" {
				at, ok := xcAt(rl, body, it.id, above)
				if !ok {
					t.Fatal("no control")
				}
				move(s, at)
				click(s, at)
				s.frame()
				now := xcItemOf(t, rl, body)
				if now.id != it.id {
					t.Fatalf("another item first after the click: %d, was %d", now.id, it.id)
				}
				// the line beside the control did not move
				_, lines := rl.EditorOf(it.id).PaintedRows()
				keep, y := it.first, it.y0
				if !above {
					keep, y = it.last, it.y1
				}
				vt, _ := rl.TextOrigin(it.id)
				found := false
				for _, pl := range lines {
					if pl.Line == keep {
						found = true
						if ny := body.Min.Y + vt + pl.Y; ny != y {
							t.Fatalf("above=%v: line %d moved from y %v to %v", above, keep+1, y, ny)
						}
					}
				}
				if !found {
					t.Fatalf("above=%v: line %d not painted after the click", above, keep+1)
				}
			} else {
				click(s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: it.y0 + 2}) // the caret in the item
				cmd := expandCmd(above)
				if !w.Run(s.h, cmd) {
					t.Fatalf("%s refused", cmd)
				}
				s.frame()
				s.frame()
			}
			a, b := xcShown(t, w, it.id)
			got[k] = [2]int{a, b}
		}
		if got[0] != got[1] {
			t.Fatalf("above=%v: the control shows lines %v, the key %v", above, got[0], got[1])
		}
	}
}

// xcShown is the first and last line item id's editor shows (from 1).
func xcShown(t *testing.T, w *Workspace, id view.ItemID) (int, int) {
	t.Helper()
	ed := w.ReviewList().EditorOf(id)
	if ed == nil {
		t.Fatal("no editor")
	}
	f, l, ok := ed.Shown()
	if !ok {
		t.Fatal("no window")
	}
	return f + 1, l + 1
}

// An item that starts at its file's first line has no ▲; one that ends at
// its last line (the empty line after the last line break is none) no ▼.
func TestExpandControlNoneAtFileEdges(t *testing.T) {
	for _, c := range []struct {
		name    string
		n, at   int
		up, dwn bool
	}{{"top", 40, 1, false, true}, {"bottom", 40, 40, true, false}, {"whole", 3, 2, false, false}} {
		t.Run(c.name, func(t *testing.T) {
			l, _ := xcLoop(t, c.n, c.at)
			rl, body := l.W.ReviewList(), reviewBody(l.W)
			it := xcItemOf(t, rl, body)
			if _, ok := xcAt(rl, body, it.id, true); ok != c.up {
				t.Errorf("▲ %v on lines %d-%d, want %v", ok, it.first+1, it.last+1, c.up)
			}
			if _, ok := xcAt(rl, body, it.id, false); ok != c.dwn {
				t.Errorf("▼ %v on lines %d-%d, want %v", ok, it.first+1, it.last+1, c.dwn)
			}
		})
	}
}

// On an edge row the + shows on hover in the cell's right half, clear of
// the control; a press there is the comment button's, not the control's.
func TestExpandControlSharesCellWithPlus(t *testing.T) {
	l, s := xcLoop(t, 40, 20)
	w := l.W
	rl, body := w.ReviewList(), reviewBody(w)
	it := xcItemOf(t, rl, body)
	up, _ := xcAt(rl, body, it.id, true)
	move(s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: up.Y}) // the pointer on the first line's text
	id, line, at, ok := plusAt(w)
	if !ok || id != it.id || line != it.first {
		t.Fatalf("no + on the first line (item %d line %d, shown %v)", id, line, ok)
	}
	_, lines := rl.EditorOf(it.id).PaintedRows()
	cell := lines[0].RowH
	if x := at.X - body.Min.X; x < cell/2 || x >= cell {
		t.Fatalf("the + at x %v, not in the right half [%v, %v)", x, cell/2, cell)
	}
	if _, ok := xcAt(rl, body, it.id, true); !ok {
		t.Fatal("▲ went while the + shows")
	}
	before := fmt.Sprint(xcShown(t, w, it.id))
	click(s, at)
	if w.comp == nil {
		t.Fatalf("a press on the + beside ▲ opened no box: %s", w.Message())
	}
	if now := fmt.Sprint(xcShown(t, w, it.id)); now != before {
		t.Fatalf("a press on the + grew the item: %s, was %s", now, before)
	}
}

// Results lists have it too: a press on ▼ is Show more lines below excerpt
// on that item (both mbuf's ExpandEdge: a step, or what remains before a
// neighbour's lines).
func TestExpandControlResults(t *testing.T) {
	var got [2]string
	for k, how := range []string{"control", "key"} {
		base, _ := xcFile(80, 0)
		l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": base}, "demo.go")
		w := l.W
		if err := w.OpenMultibuffer(s.h, []string{"demo.go:30-32"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		ml, body := w.MultibufferList(), w.bodyOf(w.listSide())
		it := xcItemOf(t, ml, body)
		at, ok := xcAt(ml, body, it.id, false)
		if !ok {
			t.Fatalf("no ▼ on results lines %d-%d of 82", it.first+1, it.last+1)
		}
		if _, ok := xcAt(ml, body, it.id, true); !ok {
			t.Fatal("no ▲")
		}
		if how == "control" {
			click(s, at)
		} else {
			click(s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: it.y0 + 2})
			if !w.Run(s.h, CmdExcerptBelow) {
				t.Fatal("the key refused")
			}
		}
		s.frame()
		s.frame()
		f, last, ok := ml.EditorOf(it.id).Shown()
		got[k] = fmt.Sprint(f, last, ok)
	}
	if got[0] != got[1] {
		t.Fatalf("the control shows %s, the key %s", got[0], got[1])
	}
}

// The brief's PNG, when KGZ_XC_SHOT names a file to write ("x.png":
// x-rest.png, the review with the pointer away; x-hover.png, on the
// first row's text, the + beside ▲; x-hot.png, on ▲).
func TestExpandControlShot(t *testing.T) {
	out := os.Getenv("KGZ_XC_SHOT")
	if out == "" {
		t.Skip("KGZ_XC_SHOT not set")
	}
	base := "package demo\n\nimport \"fmt\"\n\n// Sum adds the numbers.\nfunc Sum(xs []int) int {\n\tn := 0\n\tfor _, x := range xs {\n\t\tn += x\n\t}\n\treturn n\n}\n\n// Old is gone.\nfunc Old() {\n\tfmt.Println(\"old\")\n}\n\nfunc Keep() string {\n\treturn \"keep\"\n}\n\nfunc Mid() int {\n\treturn 1\n}\n\nfunc Tail() int {\n\treturn 2\n}\n"
	now := strings.Replace(base, "// Sum adds the numbers.", "// Sum adds the numbers, skipping negatives.", 1)
	l := chgLoopBare(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	w := l.W
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 1100, Height: 560, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	h := &testHost{}
	for end := time.Now().Add(20 * time.Second); w.cur == nil || w.Busy() || len(w.ReviewItems()) == 0; {
		if time.Now().After(end) {
			t.Fatal("no review")
		}
		o.Frame(time.Now())
		time.Sleep(10 * time.Millisecond)
	}
	for range 5 {
		o.Frame(time.Now())
	}
	shot := func(name string, at port.Point) {
		w.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: at})
		for range 3 {
			o.Frame(time.Now())
		}
		img, _, err := o.Render()
		if err != nil {
			t.Fatal(err)
		}
		p := strings.TrimSuffix(out, ".png") + "-" + name + ".png"
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: hints %q", p, w.Hints())
	}
	rl, body := w.ReviewList(), reviewBody(w)
	it := xcItemOf(t, rl, body)
	up, ok := xcAt(rl, body, it.id, true)
	if !ok {
		shot("none", port.Point{X: 5, Y: 5})
		t.Fatalf("no ▲ on lines %d-%d", it.first+1, it.last+1)
	}
	shot("rest", port.Point{X: 5, Y: 5})
	shot("hover", port.Point{X: body.Min.X + body.Dx()*0.6, Y: up.Y})
	shot("hot", up)
}

// xcAyu is cmd/miniharness's ayu-dark look (look.go), for the shots: a
// host's colours, not the editor's own.
var xcAyu = view.Theme{
	Code:   port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14},
	Canvas: 0x0D1017FF, Panel: 0x0B0E14FF, Floating: 0x141821FF, Hairline: 0x1B1F29FF, ControlBorder: 0x3D424DFF,
	Text: 0xBFBDB6FF, Secondary: 0x8A9199FF, Tertiary: 0x6C7380FF, LineNumber: 0x5A6378FF,
	You: 0x59C2FFFF, Agent: 0xD2A6FFFF, NeedsYou: 0xE6B450FF, Added: 0x7FD962FF, Removed: 0xF26D78FF,
	Syntax: view.Syntax{
		Keyword: 0xFF8F40FF, String: 0xAAD94CFF, Comment: 0x656C76FF, Number: 0xD2A6FFFF, Type: 0x59C2FFFF,
		Punct: 0xF29668FF, Func: 0xFFB454FF, Field: 0xF07178FF,
	},
}

// The front's PNGs (piece 9 ruling), in the ayu look, when KGZ_XC_AYU
// names a file to write ("x.png": x-review.png, a review item with both
// controls, the pointer on ▲ so the strip shows its hint; x-results.png, a
// results list of two excerpts of one file, the pointer on the first's ▼).
func TestExpandControlShotAyu(t *testing.T) {
	out := os.Getenv("KGZ_XC_AYU")
	if out == "" {
		t.Skip("KGZ_XC_AYU not set")
	}
	base, now := xcFile(60, 30)
	l := chgLoopBare(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	w := l.W
	if issues := w.SetTheme(xcAyu); len(issues) > 0 {
		t.Logf("contrast: %v", issues)
	}
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 1100, Height: 560, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	h := &testHost{}
	settle := func() {
		for range 5 {
			o.Frame(time.Now())
		}
	}
	for end := time.Now().Add(20 * time.Second); w.cur == nil || w.Busy() || len(w.ReviewItems()) == 0; {
		if time.Now().After(end) {
			t.Fatal("no review")
		}
		o.Frame(time.Now())
		time.Sleep(10 * time.Millisecond)
	}
	settle()
	shot := func(name string, at port.Point) {
		w.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: at})
		settle()
		img, _, err := o.Render()
		if err != nil {
			t.Fatal(err)
		}
		p := strings.TrimSuffix(out, ".png") + "-" + name + ".png"
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: hints %q", p, w.Hints())
	}
	rl, body := w.ReviewList(), reviewBody(w)
	it := xcItemOf(t, rl, body)
	up, ok := xcAt(rl, body, it.id, true)
	if !ok {
		t.Fatalf("no ▲ on lines %d-%d", it.first+1, it.last+1)
	}
	shot("review", up)

	if err := w.OpenMultibuffer(h, []string{"demo.go:10-13", "demo.go:40-42"}); err != nil {
		t.Fatal(err)
	}
	settle()
	ml, mbody := w.MultibufferList(), w.bodyOf(w.listSide())
	mi := xcItemOf(t, ml, mbody)
	down, ok := xcAt(ml, mbody, mi.id, false)
	if !ok {
		t.Fatalf("no ▼ on results lines %d-%d", mi.first+1, mi.last+1)
	}
	shot("results", down)
}

// A folded item shows none of its lines: no control (its head unfolds it).
func TestExpandControlNoneFolded(t *testing.T) {
	l, s := xcLoop(t, 40, 20)
	w := l.W
	rl, body := w.ReviewList(), reviewBody(w)
	it := xcItemOf(t, rl, body)
	_, head, text := onlyItem(t, w)
	if text != it.id {
		t.Fatalf("premise: the item painted is %d, the review's only text item %d", it.id, text)
	}
	w.codeAction(s.h, head, reviewcomp.ActMark) // a tick folds (R115)
	for range 3 {
		s.frame()
	}
	if len(foldedItems(w.ReviewComposite())) == 0 {
		t.Fatal("premise: not folded")
	}
	for _, above := range []bool{true, false} {
		if p, ok := xcAt(rl, body, it.id, above); ok {
			t.Fatalf("a folded item's control painted at %v (above=%v)", p, above)
		}
	}
}

// xcWaitMore waits for the multibuffer's first excerpt to have want ("↑ N"
// or "↓ N") more lines for its expand control to show, as the edge rows'
// "↓ N more lines" once said (piece 9), and returns the dump then.
func xcWaitMore(t *testing.T, x *controlled, want string) string {
	t.Helper()
	got := ""
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		x.s.frame()
		if l := x.l.W.MultibufferList(); l != nil {
			for _, pi := range l.PaintedItems() {
				if ed := l.EditorOf(pi.ID); !pi.Head && ed != nil {
					got = fmt.Sprintf("↑ %d ↓ %d", ed.ExpandCount(true), ed.ExpandCount(false))
					break
				}
			}
		}
		if strings.Contains(got+" ", want+" ") {
			return x.l.W.MultibufferDump()
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("the multibuffer's first excerpt has %q more, want %q", got, want)
	return ""
}

// The whole of the control's part of the cell takes the press, not just
// its glyph: a press at its corner, a pixel in from the row's top and the
// pane's edge (the split's grip stops at the edge: onDivider).
func TestExpandControlWholeCell(t *testing.T) {
	l, s := xcLoop(t, 40, 20)
	w := l.W
	rl, body := w.ReviewList(), reviewBody(w)
	it := xcItemOf(t, rl, body)
	before, _ := xcShown(t, w, it.id)
	at := port.Point{X: body.Min.X + 1, Y: it.y0 + 1}
	if w.onDivider(at) {
		t.Fatal("the split's grip takes the control's corner")
	}
	click(s, at)
	s.frame()
	if after, _ := xcShown(t, w, it.id); after >= before {
		t.Fatalf("a press at the corner of ▲'s cell: the item shows from line %d, was %d", after, before)
	}
}
