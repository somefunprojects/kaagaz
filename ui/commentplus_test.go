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
	"github.com/somefunprojects/kaagaz/view"
)

// The comment button in the review (the owner's "where's the comment box
// on the review?"): the gutter's + (R47.7) shows on the review's code
// lines while the pointer is over them, as in the file's tab, and its
// click is the comment key on that line.

// plusLine is a line the review painted whole: its item, the line (from
// 0), a window point over its text, and the line as painted.
func plusLine(t *testing.T, w *Workspace, rows int) (view.ItemID, int, port.Point, view.PaintedLine) {
	t.Helper()
	l := w.ReviewList()
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	for _, pi := range l.PaintedItems() {
		if pi.Head {
			continue
		}
		ed := l.EditorOf(pi.ID)
		vt, ok := l.TextOrigin(pi.ID)
		if ed == nil || !ok {
			continue
		}
		_, lines := ed.PaintedRows()
		for _, pl := range lines {
			if pl.R0 == 0 && pl.R1 == pl.Rows-1 && pl.Rows >= rows && strings.TrimSpace(lineText(ed, pl.Line)) != "" {
				return pi.ID, pl.Line, port.Point{X: body.Min.X + body.Dx()*0.6, Y: body.Min.Y + vt + pl.Y + pl.RowH/2}, pl
			}
		}
	}
	t.Fatalf("premise: the review painted no whole line of %d rows", rows)
	return 0, 0, port.Point{}, view.PaintedLine{}
}

func lineText(ed *view.Editor, line int) string {
	tv := ed.TextView()
	return tv.Text.Slice(tv.Text.LineStart(line), tv.Text.LineEnd(line)).String()
}

// plusAt is where the review list painted the +, in window coordinates.
func plusAt(w *Workspace) (view.ItemID, int, port.Point, bool) {
	id, line, at, _, ok := w.ReviewList().CommentButton()
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	return id, line, port.Point{X: body.Min.X + at.X, Y: body.Min.Y + at.Y}, ok
}

func move(s *surface, p port.Point) {
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: p})
	s.frame()
}

func click(s *surface, p port.Point) {
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	s.frame()
}

// composed is what the comment box is on, and where.
func composed(w *Workspace) string {
	c := w.comp
	if c == nil {
		return "no box: " + w.Message()
	}
	edit := "new"
	if c.edit != "" {
		edit = "a draft"
	}
	return fmt.Sprintf("%s L%d-%d item %d %s in %s", c.tab.path, c.first, c.last, c.mbItem, edit, w.cur.path)
}

// The + shows on the line under the pointer, in the comment cell left of
// the numbers; on it, the key strip names the command and its key.
func TestCommentPlusReviewHover(t *testing.T) {
	l, s := twoLaneSurface(t)
	w := l.W
	if _, _, _, ok := plusAt(w); ok {
		t.Fatal("a + with no pointer over the review")
	}
	id, line, p, pl := plusLine(t, w, 1)
	move(s, p)
	bid, bline, at, ok := plusAt(w)
	if !ok || bid != id || bline != line {
		t.Fatalf("hover on item %d line %d: + on item %d line %d (shown %v)", id, line, bid, bline, ok)
	}
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	if x := at.X - body.Min.X; x <= 0 || x >= pl.RowH {
		t.Fatalf("the + at x %v, not in the comment cell [0, %v)", x, pl.RowH)
	}
	want := w.keyHint(CmdComment) + " Comment on selection"
	if hs := w.Hints(); len(hs) > 0 && hs[0] == want {
		t.Fatalf("the strip names the + before the pointer is on it: %q", hs)
	}
	move(s, at)
	if hs := w.Hints(); len(hs) == 0 || hs[0] != want {
		t.Fatalf("pointer on the +: strip %q, want %q first", hs, want)
	}
	if n := strings.Count(strings.Join(w.Hints(), "|"), w.keyHint(CmdComment)+" "); n != 1 {
		t.Fatalf("the comment key named %d times: %q", n, w.Hints())
	}
}

// A click on the + is the comment key on that line: the same box, in the
// same place; again on the same line, the draft it left (R56a), as the key.
func TestCommentPlusClickIsTheKey(t *testing.T) {
	var got [2][2]string
	for k, how := range []string{"plus", "key"} {
		l, s := twoLaneSurface(t)
		w := l.W
		_, line, p, _ := plusLine(t, w, 1)
		for round := range 2 {
			if how == "plus" {
				move(s, p)
				_, bline, at, ok := plusAt(w)
				if !ok || bline != line {
					t.Fatalf("round %d: no + on line %d", round, line)
				}
				click(s, at)
			} else {
				if round == 0 {
					click(s, p) // the caret on the line
				}
				w.Run(s.h, CmdComment)
				s.frame()
			}
			got[k][round] = composed(w)
			if w.comp == nil {
				t.Fatalf("%s round %d: %s", how, round, got[k][round])
			}
			if round == 0 {
				s.driver().Type("first")
			}
			press(t, w, s.h, "esc") // kept as a draft
			s.frame()
			if w.comp != nil {
				t.Fatal("esc left the box open")
			}
		}
	}
	if got[0] != got[1] {
		t.Fatalf("the + did\n  %q\nthe key\n  %q", got[0], got[1])
	}
	if !strings.Contains(got[0][1], "a draft") {
		t.Fatalf("the second gesture on the line made a new comment: %q", got[0][1])
	}
}

// No + over a head (an item's, a file's, a section's): the key refuses
// there, and a folded head is a head.
func TestCommentPlusNotOnHeads(t *testing.T) {
	l, s := twoLaneSurface(t)
	w := l.W
	rl := w.ReviewList()
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	n := 0
	for _, pi := range rl.PaintedItems() {
		if !pi.Head {
			continue
		}
		r, _ := rl.ItemRect(pi.ID)
		for _, y := range []float32{r.Min.Y + 1, (r.Min.Y + r.Max.Y) / 2, r.Max.Y - 1} {
			move(s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: body.Min.Y + y})
			if _, _, _, ok := plusAt(w); ok {
				t.Fatalf("a + with the pointer on head %d", pi.ID)
			}
			n++
		}
	}
	if n == 0 {
		t.Fatal("premise: no head painted")
	}
}

// A wheel under a still pointer: the + is on the line under the pointer
// after the scroll, never on the line it was on.
func TestCommentPlusFollowsScroll(t *testing.T) {
	l, s := twoLaneSurface(t)
	w := l.W
	s.size = port.Point{X: 1100, Y: 420}
	s.frame()
	s.frame()
	id, line, p, pl := plusLine(t, w, 1)
	move(s, p)
	if bid, bline, _, ok := plusAt(w); !ok || bid != id || bline != line {
		t.Fatalf("setup: + on %d:%d, want %d:%d", bid, bline, id, line)
	}
	rl := w.ReviewList()
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	moved, heads := false, 0
	for step := range 12 {
		w.Event(s.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: pl.RowH * 1.5}})
		s.frame()
		s.frame()
		uid, ued, up, over := rl.TextAt(port.Point{X: p.X - body.Min.X, Y: p.Y - body.Min.Y})
		under, onLine := -1, false
		if over {
			_, lines := ued.PaintedRows()
			for _, q := range lines {
				if up.Y >= q.Y && up.Y < q.Y+float32(q.Rows)*q.RowH {
					under, onLine = q.Line, true
				}
			}
		}
		bid, bline, _, ok := plusAt(w)
		if !onLine {
			// over a head: no +; the next line under it has it again
			if ok {
				t.Fatalf("step %d: the pointer is on no line, the + on %d:%d", step, bid, bline)
			}
			heads++
			continue
		}
		if !ok || bid != uid || bline != under {
			t.Fatalf("step %d: pointer over %d:%d, + on %d:%d (shown %v)", step, uid, under, bid, bline, ok)
		}
		moved = moved || bid != id || bline != line
	}
	if !moved {
		t.Fatal("premise: the scroll never moved another line under the pointer")
	}
	if heads == 0 {
		t.Fatal("premise: no head passed under the pointer")
	}
}

// A wrapped line has its + beside its first row, whatever row the pointer
// is on; at a narrow width it stays in the comment cell, left of the
// numbers.
func TestCommentPlusWrappedNarrow(t *testing.T) {
	l, s := twoLaneSurface(t)
	w := l.W
	s.size = port.Point{X: 560, Y: 900}
	s.frame()
	s.frame()
	id, line, p, pl := plusLine(t, w, 2)
	p.Y += pl.RowH * float32(pl.Rows-1) // the last row
	move(s, p)
	bid, bline, at, ok := plusAt(w)
	if !ok || bid != id || bline != line {
		t.Fatalf("hover on the last row of %d:%d: + on %d:%d (shown %v)", id, line, bid, bline, ok)
	}
	vt, _ := w.ReviewList().TextOrigin(id)
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	if y := at.Y - body.Min.Y - vt; y < pl.Y || y >= pl.Y+pl.RowH {
		t.Fatalf("the + at y %v, not beside the first row [%v, %v)", y, pl.Y, pl.Y+pl.RowH)
	}
	if x := at.X - body.Min.X; x <= 0 || x >= pl.RowH {
		t.Fatalf("the + at x %v, not in the comment cell [0, %v)", x, pl.RowH)
	}
}

// The pointer leaving while the box opens: the box stays, and no + is
// left on the screen; none shows while the box is open.
func TestCommentPlusLeaveWhileBoxOpens(t *testing.T) {
	l, s := twoLaneSurface(t)
	w := l.W
	_, _, p, _ := plusLine(t, w, 1)
	move(s, p)
	_, _, at, ok := plusAt(w)
	if !ok {
		t.Fatal("setup: no +")
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerLeave, Pos: port.Point{X: -1, Y: -1}})
	s.frame()
	if w.comp == nil {
		t.Fatalf("no box: %q", w.Message())
	}
	if _, _, _, ok := plusAt(w); ok {
		t.Fatal("a + left after the pointer left")
	}
	move(s, p)
	if _, _, _, ok := plusAt(w); ok {
		t.Fatal("a + while the box is open")
	}
	if _, _, _, ok := w.CommentButton(); ok {
		t.Fatal("a + in the file tab while the box is open")
	}
}

// In a tour the comment key with nothing selected opens the tour's box:
// no + on its excerpts.
func TestCommentPlusNotInTour(t *testing.T) {
	x, p := tourReady(t)
	w := x.l.W
	ms := w.whereIs(w.resultsTab(p))
	body := w.bodyOf(ms)
	n := 0
	for _, pi := range p.list.PaintedItems() {
		if pi.Head {
			continue
		}
		ed := p.list.EditorOf(pi.ID)
		vt, ok := p.list.TextOrigin(pi.ID)
		if ed == nil || !ok || ed.OnComment == nil {
			continue
		}
		_, lines := ed.PaintedRows()
		for _, pl := range lines {
			move(x.s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: body.Min.Y + vt + pl.Y + pl.RowH/2})
			n++
			if _, line, _, _, ok := p.list.CommentButton(); ok {
				t.Fatalf("a + on line %d of a tour stop", line)
			}
		}
	}
	if n == 0 {
		t.Fatal("premise: no stop's line painted")
	}
	// the key there: the tour's box, as before
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	if w.inp == nil || w.inp.kind != inputTourComment {
		t.Fatal("the key no longer opens the tour's box")
	}
}

// The brief's PNGs, when KGZ_PLUS_SHOT names a file to write ("x.png":
// x-review.png, the pointer on a line of the review; x-file.png, on a
// changed line of the file's tab).
func TestCommentPlusShot(t *testing.T) {
	out := os.Getenv("KGZ_PLUS_SHOT")
	if out == "" {
		t.Skip("KGZ_PLUS_SHOT not set")
	}
	base := "package demo\n\nimport \"fmt\"\n\n// Sum adds the numbers.\nfunc Sum(xs []int) int {\n\tn := 0\n\tfor _, x := range xs {\n\t\tn += x\n\t}\n\treturn n\n}\n\n// Old is gone.\nfunc Old() {\n\tfmt.Println(\"old\")\n}\n\nfunc Keep() string {\n\treturn \"keep\"\n}\n"
	now := "package demo\n\nimport \"fmt\"\n\n// Sum adds the numbers, skipping negatives.\nfunc Sum(xs []int) int {\n\tn := 0\n\tfor _, x := range xs {\n\t\tif x < 0 {\n\t\t\tcontinue\n\t\t}\n\t\tn += x\n\t}\n\treturn n\n}\n\nfunc Keep() string {\n\treturn \"keep\"\n}\n\nfunc Hello() { fmt.Println(\"hi\") }\n"
	l := chgLoopBare(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	w := l.W
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 1100, Height: 560, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	h := &testHost{}
	for end := time.Now().Add(20 * time.Second); w.cur == nil || w.Busy() || chgMarked(w) == "" || len(w.ReviewItems()) == 0; {
		if time.Now().After(end) {
			t.Fatal("no marks or no review")
		}
		o.Frame(time.Now())
		time.Sleep(10 * time.Millisecond)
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
	for range 5 {
		o.Frame(time.Now())
	}
	if w.whereIs(w.reviewTab()) == noSide {
		t.Fatal("premise: the review is not shown")
	}
	_, _, p, _ := plusLine(t, w, 1)
	w.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: p})
	o.Frame(time.Now())
	_, _, at, ok := plusAt(w)
	if !ok {
		t.Fatal("no + in the review")
	}
	shot("review", at)
	fb := w.bodyOf(w.fileSide())
	_, lines := w.cur.ed.PaintedRows()
	for _, q := range lines {
		if q.Line == 9 { // "if x < 0 {": a line added
			shot("file", port.Point{X: fb.Min.X + q.RowH/2, Y: fb.Min.Y + q.Y + q.RowH/2})
		}
	}
}
