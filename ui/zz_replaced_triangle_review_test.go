package ui

import (
	"fmt"
	"strings"
	"testing"
)

// TestZZReplacedTriangleDroppedBase checks that a replaced range keeps its red
// triangle whenever its base lines are known and clickable, even after t.chg.base
// has been released (switching to another tab and back on a normal file, or on a
// file larger than chgLiveMax whose base is dropped while closed). In both cases
// the green bar stays clickable and opens the old lines, and pure removals keep
// their triangles; replaced ranges must not lose theirs.
func TestZZReplacedTriangleDroppedBase(t *testing.T) {
	t.Run("tab switch drops base", func(t *testing.T) {
		l, s := chgLoop(t,
			map[string]string{"a.go": "keep0\nold1\nkeep2\n", "b.go": "package b\n"},
			map[string]string{"a.go": "keep0\nnew1\nkeep2\n", "b.go": "package b\n"},
			"a.go",
		)
		w := l.W
		aTab := w.cur
		s.frame()
		text := aTab.doc.Buf.Snapshot().Text()
		key := remHunkKey(t, w, aTab, 1, 2)
		if _, ok := rplTri(w, paneLeft, key, text.LineStart(1)); !ok {
			t.Fatal("premise: replaced range has triangle before switching tabs")
		}

		// Switch away to b.go (pollChanges drops a.go's cached base text) and back.
		if err := w.Open(s.h, "b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
		if err := w.Open(s.h, "a.go", nil); err != nil {
			t.Fatal(err)
		}
		s.settle()

		// The bar is still clickable and hovering it still offers the removed lines.
		bar := rplBar(t, w, paneLeft, key, text.LineStart(1))
		if got := rplHitKey(w, paneLeft, bar); got != key {
			t.Fatalf("premise: bar hit key = %x, want %x", got, key)
		}
		move(s, bar)
		if got := w.removedHoverLabel(); got != "Show Removed Lines · 1" {
			t.Fatalf("premise: bar hover = %q, want Show Removed Lines · 1", got)
		}

		// The red triangle must still be present and open old1 when clicked.
		sp := rplSpan(t, w, paneLeft, text.LineStart(1))
		if sp.Dot == 0 {
			t.Fatalf("after switching tabs and back, replaced span lost its triangle (Dot=0, BarKey=%x, base==nil=%v)", sp.BarKey, aTab.chg.base == nil)
		}
		tri, ok := rplTri(w, paneLeft, key, text.LineStart(1))
		if !ok {
			t.Fatal("after switching tabs and back, no triangle painted at top of replaced range")
		}
		click(s, tri)
		s.settle()
		if !rplOpen(aTab.ed, "old1") {
			t.Fatal("clicking replaced triangle after tab switch did not reload base and open old1")
		}
	})

	t.Run("big file over chgLiveMax", func(t *testing.T) {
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
		l, s := chgLoop(t,
			map[string]string{"big.txt": base.String()},
			map[string]string{"big.txt": now.String()},
			"big.txt",
		)
		w := l.W
		bigTab := w.cur
		if bigTab.chg.base != nil {
			t.Fatal("premise: base > chgLiveMax should be dropped while closed")
		}
		s.frame()
		text := bigTab.doc.Buf.Snapshot().Text()
		key := remHunkKey(t, w, bigTab, 3, 5)

		// Premise: the green bar is clickable and advertises 2 removed lines.
		bar := rplBar(t, w, paneLeft, key, text.LineStart(3))
		if got := rplHitKey(w, paneLeft, bar); got != key {
			t.Fatalf("premise: big file bar hit key = %x, want %x", got, key)
		}
		move(s, bar)
		if got := w.removedHoverLabel(); got != "Show Removed Lines · 2" {
			t.Fatalf("premise: big file bar hover = %q, want Show Removed Lines · 2", got)
		}

		// The replaced range must carry its red triangle just as a pure removal does.
		sp := rplSpan(t, w, paneLeft, text.LineStart(3))
		if sp.Dot == 0 {
			t.Fatalf("big file (>chgLiveMax) replaced span has no triangle (Dot=0, BarKey=%x)", sp.BarKey)
		}
		tri, ok := rplTri(w, paneLeft, key, text.LineStart(3))
		if !ok {
			t.Fatal("big file (>chgLiveMax) replaced range painted no triangle")
		}
		click(s, tri)
		s.settle()
		if !rplOpen(bigTab.ed, "BIG_OLD_ONE", "BIG_OLD_TWO") {
			t.Fatal("clicking replaced triangle on big file did not reload base and open old lines")
		}
	})
}

// TestZZReplacedTriangleLoneCRStart checks that a replaced range whose start
// falls mid-line after a lone CR paints its closed triangle at the top edge of
// its first line (where the open removed-lines block attaches), rather than at
// the bottom edge between lines of the replaced range.
func TestZZReplacedTriangleLoneCRStart(t *testing.T) {
	base := "keep0\nkeep1\rold1\nold2\nkeep3\n"
	now := "keep0\nkeep1\rnew1\nnew2\nkeep3\n"
	l, s := chgLoop(t, map[string]string{"cr.txt": base}, map[string]string{"cr.txt": now}, "cr.txt")
	w := l.W
	s.frame()
	ed := w.cur.ed
	text := w.cur.doc.Buf.Snapshot().Text()
	key := remHunkKey(t, w, w.cur, 2, 4)

	tri, ok := rplTri(w, paneLeft, key, text.LineStart(1))
	if !ok {
		pt, has := ed.ChangeHitPoint(key)
		top, bot, _, _ := ed.RowInView(text.LineStart(1))
		t.Fatalf("replaced range starting after lone CR has no triangle at top edge of line 1 (hit=%v has=%v, line1 top=%v bot=%v)", pt, has, top, bot)
	}
	click(s, tri)
	s.frame()
	if !rplOpen(ed, "old1", "old2") {
		t.Fatal("clicking lone-CR replaced triangle did not open old1, old2")
	}
}
