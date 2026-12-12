package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// A range where old lines were replaced by new ones carries the red
// triangle a pure removal has, at the top edge of its first line, keyed as
// its bar: the reader sees that there are old lines behind the green.

// rplSpan is the change span of side p's file view starting at off.
func rplSpan(t *testing.T, w *Workspace, p paneID, off int) decor.Span {
	t.Helper()
	ed := w.sides[p].cur.ed
	snap := w.sides[p].cur.file.doc.Buf.Snapshot()
	for _, sp := range ed.Decor(snap, 0, snap.Text().Len()) {
		if sp.Tick == decor.TickChange && sp.From == off {
			return sp
		}
	}
	t.Fatalf("no change span at %d", off)
	return decor.Span{}
}

// rplTri is the window point of the closed triangle of key on side p, which
// sits on the top edge of the row of off; false when no triangle of key is
// painted there (only its bar, or nothing).
func rplTri(w *Workspace, p paneID, key uint64, off int) (port.Point, bool) {
	ed := w.sides[p].cur.ed
	c, ok := ed.ChangeHitPoint(key) // a triangle's hit before a bar's
	if !ok {
		return port.Point{}, false
	}
	top, _, _, ok := ed.RowInView(off)
	if !ok {
		return port.Point{}, false
	}
	if k, _, ok := ed.ChangeHitAt(c); !ok || k != key || c.Y < top-ed.LineHeight()*0.4 || c.Y > top+ed.LineHeight()*0.4 {
		return port.Point{}, false
	}
	body := w.lay.body[p]
	return port.Point{X: body.Min.X + c.X, Y: body.Min.Y + c.Y}, true
}

// rplBar is the window point in the middle of the row of off in the change
// column of side p: on a bar there, clear of any triangle's hit.
func rplBar(t *testing.T, w *Workspace, p paneID, key uint64, off int) port.Point {
	t.Helper()
	ed := w.sides[p].cur.ed
	c, ok := ed.ChangeHitPoint(key)
	if !ok {
		t.Fatalf("no change hit of key %x", key)
	}
	top, bot, _, ok := ed.RowInView(off)
	if !ok {
		t.Fatal("no row")
	}
	body := w.lay.body[p]
	return port.Point{X: body.Min.X + c.X, Y: body.Min.Y + (top+bot)/2}
}

// rplHitKey is the change mark key under window point q of side p.
func rplHitKey(w *Workspace, p paneID, q port.Point) uint64 {
	body := w.lay.body[p]
	k, _, ok := w.sides[p].cur.ed.ChangeHitAt(port.Point{X: q.X - body.Min.X, Y: q.Y - body.Min.Y})
	if !ok {
		return 0
	}
	return k
}

// rplClosedDots counts the spans that would paint a closed triangle of key.
func rplClosedDots(w *Workspace, p paneID, key uint64) int {
	ed := w.sides[p].cur.ed
	snap := w.sides[p].cur.file.doc.Buf.Snapshot()
	n := 0
	for _, sp := range ed.Decor(snap, 0, snap.Text().Len()) {
		if sp.Dot != 0 && !sp.DotOpen && sp.BarKey == key {
			n++
		}
	}
	return n
}

// rplOpen reports whether ed painted every one of olds as removed rows.
func rplOpen(ed *view.Editor, olds ...string) bool {
	for _, o := range olds {
		if !paintedBlockText(ed, o) {
			return false
		}
	}
	return true
}

// Cases 1, 2 and 3: a pure addition has no triangle and no click; a
// replaced range has the triangle, the same hover as its bar, and the two
// open and close the same rows either way round; while open, the hunk has
// one triangle (the open block's).
func TestReplacedTriangleCore(t *testing.T) {
	base := "a\nold1\nold2\nold3\nb\nc\n"
	now := "a\nnew1\nnew2\nb\nadded1\nadded2\nc\n"
	l, s := chgLoop(t, map[string]string{"r.go": base}, map[string]string{"r.go": now}, "r.go")
	w := l.W
	s.frame()
	ed := w.cur.ed
	text := w.cur.doc.Buf.Snapshot().Text()

	ticks := 0
	snap := w.cur.doc.Buf.Snapshot()
	for _, sp := range ed.Decor(snap, 0, text.Len()) {
		if sp.Tick == decor.TickChange {
			ticks++
		}
	}
	if ticks != 2 {
		t.Fatalf("change spans %d, want 2 (one each, no second span for the triangle)", ticks)
	}

	// 1: the pure addition
	add := rplSpan(t, w, paneLeft, text.LineStart(4))
	if add.Dot != 0 || add.BarKey != 0 || add.Bar == 0 || add.LineBg == 0 {
		t.Fatalf("pure addition span %+v, want bar and wash only", add)
	}
	if k := rplHitKey(w, paneLeft, rplBar(t, w, paneLeft, remHunkKey(t, w, w.cur, 1, 4), text.LineStart(5))); k != 0 {
		t.Fatalf("pure addition's bar is clickable: key %x", k)
	}

	// 2: the replaced range
	key := remHunkKey(t, w, w.cur, 1, 4)
	rep := rplSpan(t, w, paneLeft, text.LineStart(1))
	if rep.Dot == 0 || rep.DotOpen || rep.BarKey != key || rep.Bar == 0 || rep.LineBg == 0 {
		t.Fatalf("replaced span %+v, want bar, wash and a closed triangle keyed %x", rep, key)
	}
	tri, ok := rplTri(w, paneLeft, key, text.LineStart(1))
	if !ok {
		t.Fatal("no triangle at the top of the replaced range's first line")
	}
	bar := rplBar(t, w, paneLeft, key, text.LineStart(2))
	if rplHitKey(w, paneLeft, bar) != key {
		t.Fatal("premise: the bar's point does not hit the hunk")
	}
	for _, q := range []port.Point{tri, bar} {
		move(s, q)
		if got := w.removedHoverLabel(); got != "Show Removed Lines · 3" {
			t.Fatalf("hover at %v = %q, want Show Removed Lines · 3", q, got)
		}
	}
	olds := []string{"old1", "old2", "old3"}

	// open by the triangle, close by the bar
	click(s, tri)
	s.frame()
	if !rplOpen(ed, olds...) {
		t.Fatal("triangle's click did not open old1..old3")
	}
	// 3: one triangle while open, the block's
	if n := rplClosedDots(w, paneLeft, key); n != 0 {
		t.Fatalf("%d closed triangles of an open hunk", n)
	}
	if !rplSpan(t, w, paneLeft, text.LineStart(1)).DotOpen {
		t.Fatal("open hunk's span not DotOpen")
	}
	open, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("open block's triangle missing")
	}
	rowPt, _ := ed.BlockRowPoint(func(_ uint64, _ int, s string) bool { return strings.Contains(s, "old1") })
	if body := w.lay.body[paneLeft]; open.Y-body.Min.Y > rowPt.Y {
		t.Fatalf("the open hunk's triangle (y %v) is not at the block's top (old1 at %v)", open.Y-body.Min.Y, rowPt.Y)
	}
	barOpen := rplBar(t, w, paneLeft, key, text.LineStart(2))
	move(s, barOpen)
	if got := w.removedHoverLabel(); got != "Hide Removed Lines" {
		t.Fatalf("open hover on bar = %q", got)
	}
	click(s, barOpen)
	s.frame()
	if paintedBlockText(ed, "old1") {
		t.Fatal("bar's click did not close what the triangle opened")
	}
	if rplClosedDots(w, paneLeft, key) != 1 {
		t.Fatal("closed triangle not back after close")
	}

	// open by the bar, close by the triangle
	click(s, rplBar(t, w, paneLeft, key, text.LineStart(2)))
	s.frame()
	if !rplOpen(ed, olds...) {
		t.Fatal("bar's click did not open old1..old3")
	}
	open, ok = remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("open block's triangle missing")
	}
	move(s, open)
	if got := w.removedHoverLabel(); got != "Hide Removed Lines" {
		t.Fatalf("open hover on triangle = %q", got)
	}
	click(s, open)
	s.frame()
	if paintedBlockText(ed, "old1") {
		t.Fatal("triangle's click did not close what the bar opened")
	}
	tri2, ok := rplTri(w, paneLeft, key, text.LineStart(1))
	if !ok || tri2 != tri {
		t.Fatalf("closed triangle after close at %v (%v), want %v", tri2, ok, tri)
	}
}

// Case 4: replaced ranges one line apart: each its own triangle and key,
// and a click opens only its own old line.
func TestReplacedTriangleNeighbours(t *testing.T) {
	var base, now strings.Builder
	for i := range 6 {
		fmt.Fprintf(&base, "keep%d\nold%d\n", i, i)
		fmt.Fprintf(&now, "keep%d\nnew%d\n", i, i)
	}
	l, s := chgLoop(t, map[string]string{"n.go": base.String()}, map[string]string{"n.go": now.String()}, "n.go")
	w := l.W
	s.frame()
	ed := w.cur.ed
	text := w.cur.doc.Buf.Snapshot().Text()
	if got := chgMarked(w); got != "L2-L2 L4-L4 L6-L6 L8-L8 L10-L10 L12-L12" {
		t.Fatalf("premise: marks %q", got)
	}
	seen := map[uint64]bool{}
	for i := range 6 {
		key := remHunkKey(t, w, w.cur, 2*i+1, 2*i+2)
		if seen[key] {
			t.Fatalf("hunk %d shares a key", i)
		}
		seen[key] = true
		tri, ok := rplTri(w, paneLeft, key, text.LineStart(2*i+1))
		if !ok {
			t.Fatalf("hunk %d has no triangle", i)
		}
		if k := rplHitKey(w, paneLeft, tri); k != key {
			t.Fatalf("hunk %d's triangle hits key %x, want %x", i, k, key)
		}
	}
	key := remHunkKey(t, w, w.cur, 7, 8) // old3
	tri, _ := rplTri(w, paneLeft, key, text.LineStart(7))
	click(s, tri)
	s.frame()
	for i := range 6 {
		if got := paintedBlockText(ed, fmt.Sprintf("old%d", i)); got != (i == 3) {
			t.Fatalf("after a click on hunk 3's triangle, old%d painted %v", i, got)
		}
	}
	click(s, tri)
	s.frame()
	if paintedBlockText(ed, "old3") {
		t.Fatal("second click on the same spot did not close old3")
	}
}

// Case 5: a soft-wrapped first line, line 0, the last line, and a range
// whose first line is scrolled above the view.
func TestReplacedTriangleEdges(t *testing.T) {
	t.Run("soft wrap", func(t *testing.T) {
		long := "new " + strings.Repeat("word ", 60)
		base := "keep0\nold1\nold2\nkeep3\n"
		now := "keep0\n" + long + "\nnew2\nkeep3\n"
		l, s := chgLoop(t, map[string]string{"w.txt": base}, map[string]string{"w.txt": now}, "w.txt")
		w := l.W
		s.size = port.Point{X: 360, Y: 500}
		w.cur.ed.Wrap = true
		s.frame()
		s.frame()
		text := w.cur.doc.Buf.Snapshot().Text()
		key := remHunkKey(t, w, w.cur, 1, 3)
		tri, ok := rplTri(w, paneLeft, key, text.LineStart(1))
		if !ok {
			t.Fatal("no triangle on the wrapped first line's top row")
		}
		click(s, tri)
		s.frame()
		if !rplOpen(w.cur.ed, "old1", "old2") {
			t.Fatal("triangle on a wrapped line did not open old1, old2")
		}
	})
	t.Run("line 0", func(t *testing.T) {
		l, s := chgLoop(t, map[string]string{"z.go": "old0\nold1\nkeep\n"}, map[string]string{"z.go": "new0\nnew1\nkeep\n"}, "z.go")
		w := l.W
		s.frame()
		key := remHunkKey(t, w, w.cur, 0, 2)
		tri, ok := rplTri(w, paneLeft, key, 0)
		if !ok {
			t.Fatal("no triangle at line 0")
		}
		click(s, tri)
		s.frame()
		s.frame()
		if !rplOpen(w.cur.ed, "old0", "old1") {
			t.Fatal("line 0 triangle did not open old0, old1")
		}
		open, ok := remWinPoint(w, paneLeft, key)
		if !ok {
			t.Fatal("open block's triangle missing at line 0")
		}
		click(s, open)
		s.frame()
		if paintedBlockText(w.cur.ed, "old0") {
			t.Fatal("line 0 block did not close")
		}
	})
	t.Run("last line", func(t *testing.T) {
		l, s := chgLoop(t, map[string]string{"e.go": "keep0\nkeep1\nold_last\n"}, map[string]string{"e.go": "keep0\nkeep1\nnew_last\n"}, "e.go")
		w := l.W
		s.frame()
		text := w.cur.doc.Buf.Snapshot().Text()
		key := remHunkKey(t, w, w.cur, 2, 3)
		tri, ok := rplTri(w, paneLeft, key, text.LineStart(2))
		if !ok {
			t.Fatal("no triangle on the last line")
		}
		click(s, tri)
		s.frame()
		if !rplOpen(w.cur.ed, "old_last") {
			t.Fatal("last line's triangle did not open old_last")
		}
	})
	t.Run("first line above the view", func(t *testing.T) {
		var base, now strings.Builder
		for i := range 200 {
			if i >= 10 && i < 150 {
				fmt.Fprintf(&base, "old%d\n", i)
				fmt.Fprintf(&now, "new%d\n", i)
				continue
			}
			fmt.Fprintf(&base, "keep%d\n", i)
			fmt.Fprintf(&now, "keep%d\n", i)
		}
		l, s := chgLoop(t, map[string]string{"s.go": base.String()}, map[string]string{"s.go": now.String()}, "s.go")
		w := l.W
		s.size = port.Point{X: 900, Y: 400}
		s.frame()
		ed := w.cur.ed
		text := w.cur.doc.Buf.Snapshot().Text()
		ed.Jump(paneHost{s.h}, text.LineStart(100), text.LineStart(100))
		s.frame()
		s.frame()
		key := remHunkKey(t, w, w.cur, 10, 150)
		if top, _, _, _ := ed.RowInView(text.LineStart(10)); top >= 0 {
			t.Fatalf("premise: line 10 in view (top %v)", top)
		}
		vis := -1
		for i := 11; i < 150 && vis < 0; i++ {
			if top, bot, h, _ := ed.RowInView(text.LineStart(i)); top >= 0 && bot <= h {
				vis = i
			}
		}
		if vis < 0 {
			t.Fatal("premise: no line of the range in view")
		}
		// the reader sees the bar and wash, no triangle: its edge is off screen
		if _, ok := rplTri(w, paneLeft, key, text.LineStart(10)); ok {
			t.Fatal("a triangle for a first line above the view")
		}
		bar := rplBar(t, w, paneLeft, key, text.LineStart(vis))
		if rplHitKey(w, paneLeft, bar) != key {
			t.Fatal("the visible bar is not clickable")
		}
		click(s, bar)
		s.frame()
		s.frame()
		// the click opens the block above line 10 and brings it into view
		if !paintedBlockText(ed, "old10") {
			t.Fatal("bar's click did not show old10")
		}
	})
}

// Case 6: a replaced range inside a fold paints no triangle and has no hit
// while folded, and has its triangle back when unfolded.
func TestReplacedTriangleFold(t *testing.T) {
	base := "package p\n\nfunc A() {\n\told1\n\told2\n\treturn\n}\n"
	now := "package p\n\nfunc A() {\n\tnew1\n\treturn\n}\n"
	l, s := chgLoop(t, map[string]string{"f.go": base}, map[string]string{"f.go": now}, "f.go")
	w := l.W
	s.frame()
	ed := w.cur.ed
	text := w.cur.doc.Buf.Snapshot().Text()
	key := remHunkKey(t, w, w.cur, 3, 5)
	if _, ok := rplTri(w, paneLeft, key, text.LineStart(3)); !ok {
		t.Fatal("premise: no triangle before the fold")
	}
	ed.SelectRange(paneHost{s.h}, text.LineStart(2), text.LineStart(2))
	s.frame()
	if !ed.Fold() {
		t.Fatal("premise: fold refused")
	}
	s.frame()
	if _, ok := ed.ChangeHitPoint(key); ok {
		t.Fatal("a folded replaced range has a change hit")
	}
	if !ed.Unfold() {
		t.Fatal("premise: unfold refused")
	}
	s.frame()
	tri, ok := rplTri(w, paneLeft, key, text.LineStart(3))
	if !ok {
		t.Fatal("no triangle after unfold")
	}
	click(s, tri)
	s.frame()
	if !rplOpen(ed, "old1", "old2") {
		t.Fatal("triangle after unfold did not open")
	}
}

// Case 7: a tour stop over a replaced range keeps its wash and bar and has
// no triangle or click (ttMarks fails on either).
func TestReplacedTriangleTour(t *testing.T) {
	l, s := ttRig(t)
	w := l.W
	p, _ := ttOpen(t, l, s)
	if got := tabMarks(w, "pkg/c.go"); got != "L3-L4 L6-L7 ^L16" {
		t.Fatalf("premise: c.go's own diff %q", got)
	}
	tb := w.tabs["pkg/c.go"]
	snap := tb.doc.Buf.Snapshot()
	n := 0
	for _, sp := range w.changeMarks(tb, snap, 0, snap.Text().Len()) {
		if sp.To > sp.From && sp.Dot != 0 {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("premise: %d replaced ranges carry a triangle in c.go's marks, want 2", n)
	}
	if got := ttStop(t, p, 0); got != "L3-L3" {
		t.Fatalf("stop 1 marks %q, want L3-L3", got)
	}
	if got := ttStop(t, p, 1); got != "L7-L7" {
		t.Fatalf("stop 2 marks %q, want L7-L7", got)
	}
}

// Case 8: the same file on both sides: each side's triangle follows its
// own open set.
func TestReplacedTriangleTwoSides(t *testing.T) {
	base := "l0\nold1\nl2\nl3\nold4\nl5\n"
	now := "l0\nnew1\nl2\nl3\nnew4\nl5\n"
	l, s := chgLoop(t, map[string]string{"two.go": base}, map[string]string{"two.go": now}, "two.go")
	w := l.W
	s.size = port.Point{X: 1600, Y: 900}
	s.frame()
	w.splitTab(s.h)
	s.settle()
	if !w.twoSides() || w.sides[paneLeft].cur.ed == w.sides[paneRight].cur.ed {
		t.Fatal("premise: two editors of two.go")
	}
	text := w.cur.doc.Buf.Snapshot().Text()
	kA := remHunkKey(t, w, w.cur, 1, 2)
	kB := remHunkKey(t, w, w.cur, 4, 5)
	triA, ok := rplTri(w, paneLeft, kA, text.LineStart(1))
	if !ok {
		t.Fatal("no left triangle A")
	}
	click(s, triA)
	s.frame()
	if rplClosedDots(w, paneLeft, kA) != 0 || rplClosedDots(w, paneRight, kA) != 1 {
		t.Fatal("A opened on the left: left has no closed triangle, right keeps its own")
	}
	if _, ok := rplTri(w, paneRight, kA, text.LineStart(1)); !ok {
		t.Fatal("right side lost its closed triangle A")
	}
	triB, ok := rplTri(w, paneRight, kB, text.LineStart(4))
	if !ok {
		t.Fatal("no right triangle B")
	}
	click(s, triB)
	s.frame()
	if !paintedBlockText(w.sides[paneRight].cur.ed, "old4") || paintedBlockText(w.sides[paneLeft].cur.ed, "old4") {
		t.Fatal("B opened on the right only")
	}
	if rplClosedDots(w, paneLeft, kB) != 1 || rplClosedDots(w, paneRight, kB) != 0 {
		t.Fatal("B's closed triangles do not follow each side's open set")
	}
}

// Case 9: no base: no mark to click. A base dropped for size: the triangle
// is there exactly when the click key is (front, 2026-12-12), and its click
// opens the old lines (the click loads the base again).
func TestReplacedTriangleNoBase(t *testing.T) {
	t.Run("untracked", func(t *testing.T) {
		l, s := chgLoop(t, map[string]string{"a.go": "a\n"}, map[string]string{"u.go": "x\ny\n"}, "u.go")
		s.frame()
		snap := l.W.cur.doc.Buf.Snapshot()
		for _, sp := range l.W.cur.ed.Decor(snap, 0, snap.Text().Len()) {
			if sp.Dot != 0 || sp.BarKey != 0 {
				t.Fatalf("untracked file has a change mark: %+v", sp)
			}
		}
	})
	t.Run("base dropped for size", func(t *testing.T) {
		var base, now strings.Builder
		pad := strings.Repeat("a", 95) + "\n"
		for i := range 6400 {
			if i == 3 {
				base.WriteString("BIG_OLD_ONE\nBIG_OLD_TWO\n")
				now.WriteString("BIG_NEW\n")
				continue
			}
			fmt.Fprintf(&base, "%04d %s", i, pad)
			fmt.Fprintf(&now, "%04d %s", i, pad)
		}
		l, s := chgLoop(t, map[string]string{"big.txt": base.String()}, map[string]string{"big.txt": now.String()}, "big.txt")
		w := l.W
		if w.cur.chg.base != nil {
			t.Fatal("premise: base above chgLiveMax should be dropped")
		}
		s.frame()
		text := w.cur.doc.Buf.Snapshot().Text()
		key := remHunkKey(t, w, w.cur, 3, 5)
		if sp := rplSpan(t, w, paneLeft, text.LineStart(3)); sp.Dot == 0 || sp.BarKey != key {
			t.Fatalf("replaced span %+v: want the triangle with its click key %x", sp, key)
		}
		tri, ok := rplTri(w, paneLeft, key, text.LineStart(3))
		if !ok {
			t.Fatal("no triangle on a dropped-base replaced range")
		}
		click(s, tri)
		s.settle()
		if !rplOpen(w.cur.ed, "BIG_OLD_ONE", "BIG_OLD_TWO") {
			t.Fatal("the triangle of a dropped-base range opened nothing")
		}
	})
}

// A removal with no click key (base line ranges not parallel to the
// changes; no normal path makes that, so the test sets it) still shows its
// triangle, as on editor; a replaced range with no key shows none.
func TestReplacedTriangleNoKeyRemoval(t *testing.T) {
	base := "k0\ngone\nk2\nold3\nk4\n"
	now := "k0\nk2\nnew3\nk4\n"
	l, s := chgLoop(t, map[string]string{"k.go": base}, map[string]string{"k.go": now}, "k.go")
	w := l.W
	if got := chgMarked(w); got != "^L2 L3-L3" {
		t.Fatalf("premise: marks %q", got)
	}
	w.cur.chg.baseLines = nil
	s.frame()
	text := w.cur.doc.Buf.Snapshot().Text()
	if sp := rplSpan(t, w, paneLeft, text.LineStart(1)); sp.Dot == 0 || sp.BarKey != 0 || sp.To != sp.From {
		t.Fatalf("keyless removal span %+v: want its triangle, no key", sp)
	}
	if sp := rplSpan(t, w, paneLeft, text.LineStart(2)); sp.Dot != 0 || sp.BarKey != 0 || sp.Bar == 0 {
		t.Fatalf("keyless replaced span %+v: want bar, no triangle, no key", sp)
	}
}
