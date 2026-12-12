package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Angle 1 — Move-lines + comments (R84 / R90(3) / b-ghost moveTears).
// When two cursors separated by one line move past two lines that happen to
// have identical text (e.g. closing braces "}" or blank lines), change.New
// merges the first block's deletion with the second block's insertion into a
// no-op replacement. moveTears checks the unrefined change.Set and approves the
// move, then Buffer.Apply's withoutNoops drops the merged replacement, which
// causes restores() to drop the second comment's restore: one comment is
// silently orphaned (Deleted=true) and the other lands on the wrong line.
func TestZZHuntA1MoveLinesMultiCursorIdenticalLinesOrphansComment(t *testing.T) {
	t.Run("MoveLineDown", func(t *testing.T) {
		src := "func a()\n}\nfunc b()\n}\n"
		x := newHarness(t, src)

		// Comment C on line 2 ("}", bytes 9..10) and comment D on line 4 ("}", bytes 20..21).
		l2Start := x.doc.Buf.Snapshot().Text().LineStart(1)
		l2End := x.doc.Buf.Snapshot().Text().LineEnd(1)
		l4Start := x.doc.Buf.Snapshot().Text().LineStart(3)
		l4End := x.doc.Buf.Snapshot().Text().LineEnd(3)

		mc, err := x.doc.Buf.AddMarker(marker.Spec{
			Start: l2Start, End: l2End,
			Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
		})
		if err != nil {
			t.Fatal(err)
		}
		md, err := x.doc.Buf.AddMarker(marker.Spec{
			Start: l4Start, End: l4End,
			Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
		})
		if err != nil {
			t.Fatal(err)
		}

		// Two cursors: line 1 ("func a()") and line 3 ("func b()").
		l1 := x.doc.Buf.Snapshot().Text().LineStart(0)
		l3 := x.doc.Buf.Snapshot().Text().LineStart(2)
		x.setSel(0, selection.Caret(l1), selection.Caret(l3))

		x.do("edit.moveLineDown")

		wantText := "}\nfunc a()\n}\nfunc b()\n"
		if got := x.text(); got != wantText {
			// If the move refused cleanly, both comments must stay intact on lines 2 and 4.
			snap := x.doc.Buf.Snapshot()
			gc, _ := snap.Marker(mc.ID)
			gd, _ := snap.Marker(md.ID)
			if gc.Deleted || gd.Deleted {
				t.Fatalf("refused move left comment deleted: C=%+v D=%+v", gc, gd)
			}
			return
		}

		// Move succeeded: line 2's "}" moved to line 1 and line 4's "}" moved to line 3.
		// Neither comment may be orphaned, and each must stay on its own line.
		snap := x.doc.Buf.Snapshot()
		gc, okC := snap.Marker(mc.ID)
		gd, okD := snap.Marker(md.ID)
		if !okC || !okD {
			t.Fatalf("markers missing: okC=%v okD=%v", okC, okD)
		}
		if gd.Deleted {
			t.Errorf("comment D (originally on line 4) was silently orphaned by edit.moveLineDown: %+v", gd)
		}
		if gc.Deleted {
			t.Errorf("comment C (originally on line 2) was silently orphaned by edit.moveLineDown: %+v", gc)
		}
		if gotLineC := snap.Text().OffsetToPoint(gc.Start).Line; !gc.Deleted && gotLineC != 0 {
			t.Errorf("comment C (originally on line 2) landed on line %d instead of line 1 (0-based 0)", gotLineC+1)
		}
		if gotLineD := snap.Text().OffsetToPoint(gd.Start).Line; !gd.Deleted && gotLineD != 2 {
			t.Errorf("comment D (originally on line 4) landed on line %d instead of line 3 (0-based 2)", gotLineD+1)
		}
	})

	t.Run("MoveLineUp", func(t *testing.T) {
		src := "}\nfunc a()\n}\nfunc b()\n"
		x := newHarness(t, src)

		// Comment C on line 1 ("}") and comment D on line 3 ("}").
		l1Start := x.doc.Buf.Snapshot().Text().LineStart(0)
		l1End := x.doc.Buf.Snapshot().Text().LineEnd(0)
		l3Start := x.doc.Buf.Snapshot().Text().LineStart(2)
		l3End := x.doc.Buf.Snapshot().Text().LineEnd(2)

		mc, err := x.doc.Buf.AddMarker(marker.Spec{
			Start: l1Start, End: l1End,
			Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
		})
		if err != nil {
			t.Fatal(err)
		}
		md, err := x.doc.Buf.AddMarker(marker.Spec{
			Start: l3Start, End: l3End,
			Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
		})
		if err != nil {
			t.Fatal(err)
		}

		// Two cursors: line 2 ("func a()") and line 4 ("func b()").
		l2 := x.doc.Buf.Snapshot().Text().LineStart(1)
		l4 := x.doc.Buf.Snapshot().Text().LineStart(3)
		x.setSel(0, selection.Caret(l2), selection.Caret(l4))

		x.do("edit.moveLineUp")

		wantText := "func a()\n}\nfunc b()\n}\n"
		if got := x.text(); got != wantText {
			snap := x.doc.Buf.Snapshot()
			gc, _ := snap.Marker(mc.ID)
			gd, _ := snap.Marker(md.ID)
			if gc.Deleted || gd.Deleted {
				t.Fatalf("refused move left comment deleted: C=%+v D=%+v", gc, gd)
			}
			return
		}

		// Move succeeded: line 1's "}" moved to line 2 and line 3's "}" moved to line 4.
		snap := x.doc.Buf.Snapshot()
		gc, _ := snap.Marker(mc.ID)
		gd, _ := snap.Marker(md.ID)
		if gc.Deleted {
			t.Errorf("comment C (originally on line 1) was silently orphaned by edit.moveLineUp: %+v", gc)
		}
		if gd.Deleted {
			t.Errorf("comment D (originally on line 3) was silently orphaned by edit.moveLineUp: %+v", gd)
		}
		if gotLineC := snap.Text().OffsetToPoint(gc.Start).Line; !gc.Deleted && gotLineC != 1 {
			t.Errorf("comment C (originally on line 1) landed on line %d instead of line 2 (0-based 1)", gotLineC+1)
		}
		if gotLineD := snap.Text().OffsetToPoint(gd.Start).Line; !gd.Deleted && gotLineD != 3 {
			t.Errorf("comment D (originally on line 3) landed on line %d instead of line 4 (0-based 3)", gotLineD+1)
		}
	})
}
