package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/selection"
)

func TestMoveLinesMultiCursorIdenticalLinesUndoRedo(t *testing.T) {
	t.Run("MoveLineDownUndoRedo", func(t *testing.T) {
		src := "func a()\n}\nfunc b()\n}\n"
		x := newHarness(t, src)

		snap0 := x.doc.Buf.Snapshot()
		mc, err := x.doc.Buf.AddMarker(marker.Spec{
			Start: snap0.Text().LineStart(1), End: snap0.Text().LineEnd(1),
			Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
		})
		if err != nil {
			t.Fatal(err)
		}
		md, err := x.doc.Buf.AddMarker(marker.Spec{
			Start: snap0.Text().LineStart(3), End: snap0.Text().LineEnd(3),
			Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
		})
		if err != nil {
			t.Fatal(err)
		}

		x.setSel(0, selection.Caret(snap0.Text().LineStart(0)), selection.Caret(snap0.Text().LineStart(2)))
		x.do("edit.moveLineDown")

		if got, want := x.text(), "}\nfunc a()\n}\nfunc b()\n"; got != want {
			t.Fatalf("after moveLineDown: got %q, want %q", got, want)
		}
		checkLine := func(step string, id marker.ID, wantLine int) {
			t.Helper()
			s := x.doc.Buf.Snapshot()
			m, ok := s.Marker(id)
			if !ok || m.Deleted {
				t.Fatalf("%s: marker %v missing or deleted: ok=%v %+v", step, id, ok, m)
			}
			if got := s.Text().OffsetToPoint(m.Start).Line; got != wantLine {
				t.Fatalf("%s: marker %v on line %d, want %d", step, id, got, wantLine)
			}
			if got := s.Text().Slice(m.Start, m.End).String(); got != "}" {
				t.Fatalf("%s: marker %v text %q, want %q", step, id, got, "}")
			}
		}
		checkLine("moveLineDown", mc.ID, 0)
		checkLine("moveLineDown", md.ID, 2)

		x.do("edit.undo")
		if got := x.text(); got != src {
			t.Fatalf("after undo: got %q, want %q", got, src)
		}
		checkLine("undo", mc.ID, 1)
		checkLine("undo", md.ID, 3)

		x.do("edit.redo")
		if got, want := x.text(), "}\nfunc a()\n}\nfunc b()\n"; got != want {
			t.Fatalf("after redo: got %q, want %q", got, want)
		}
		checkLine("redo", mc.ID, 0)
		checkLine("redo", md.ID, 2)
	})

	t.Run("ThreeCursorsIdenticalBlankLinesAndUndo", func(t *testing.T) {
		src := "a\n\nb\n\nc\n\n"
		x := newHarness(t, src)
		snap0 := x.doc.Buf.Snapshot()
		var ids []marker.ID
		for _, line := range []int{1, 3, 5} {
			m, err := x.doc.Buf.AddMarker(marker.Spec{
				Start: snap0.Text().LineStart(line), End: snap0.Text().LineStart(line + 1),
				Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
			})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, m.ID)
		}
		x.setSel(0,
			selection.Caret(snap0.Text().LineStart(0)),
			selection.Caret(snap0.Text().LineStart(2)),
			selection.Caret(snap0.Text().LineStart(4)),
		)
		x.do("edit.moveLineDown")
		if got, want := x.text(), "\na\n\nb\n\nc\n"; got != want {
			t.Fatalf("after moveLineDown: got %q, want %q", got, want)
		}
		snap1 := x.doc.Buf.Snapshot()
		for i, wantLine := range []int{0, 2, 4} {
			m, _ := snap1.Marker(ids[i])
			if m.Deleted || snap1.Text().OffsetToPoint(m.Start).Line != wantLine {
				t.Fatalf("comment %d after move: %+v (line %d, want %d)", i, m, snap1.Text().OffsetToPoint(m.Start).Line, wantLine)
			}
		}
		x.do("edit.undo")
		snap2 := x.doc.Buf.Snapshot()
		for i, wantLine := range []int{1, 3, 5} {
			m, _ := snap2.Marker(ids[i])
			if m.Deleted || snap2.Text().OffsetToPoint(m.Start).Line != wantLine {
				t.Fatalf("comment %d after undo: %+v (line %d, want %d)", i, m, snap2.Text().OffsetToPoint(m.Start).Line, wantLine)
			}
		}
	})

	t.Run("MoveLineDownIdenticalNoFinalNewline", func(t *testing.T) {
		src := "func a()\n}\nfunc b()\n}"
		x := newHarness(t, src)
		snap0 := x.doc.Buf.Snapshot()
		mc, err := x.doc.Buf.AddMarker(marker.Spec{
			Start: snap0.Text().LineStart(1), End: snap0.Text().LineEnd(1),
			Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
		})
		if err != nil {
			t.Fatal(err)
		}
		md, err := x.doc.Buf.AddMarker(marker.Spec{
			Start: snap0.Text().LineStart(3), End: snap0.Text().LineEnd(3),
			Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse,
		})
		if err != nil {
			t.Fatal(err)
		}
		x.setSel(0, selection.Caret(snap0.Text().LineStart(0)), selection.Caret(snap0.Text().LineStart(2)))
		x.do("edit.moveLineDown")
		if got, want := x.text(), "}\nfunc a()\n}\nfunc b()"; got != want {
			t.Fatalf("after moveLineDown: got %q, want %q", got, want)
		}
		snap1 := x.doc.Buf.Snapshot()
		gc, _ := snap1.Marker(mc.ID)
		gd, _ := snap1.Marker(md.ID)
		if gc.Deleted || gd.Deleted {
			t.Fatalf("comments deleted: C=%+v D=%+v", gc, gd)
		}
		if snap1.Text().OffsetToPoint(gc.Start).Line != 0 || snap1.Text().OffsetToPoint(gd.Start).Line != 2 {
			t.Fatalf("wrong lines: C=%d D=%d", snap1.Text().OffsetToPoint(gc.Start).Line, snap1.Text().OffsetToPoint(gd.Start).Line)
		}
		x.do("edit.undo")
		snap2 := x.doc.Buf.Snapshot()
		gc, _ = snap2.Marker(mc.ID)
		gd, _ = snap2.Marker(md.ID)
		if gc.Deleted || gd.Deleted || snap2.Text().OffsetToPoint(gc.Start).Line != 1 || snap2.Text().OffsetToPoint(gd.Start).Line != 3 {
			t.Fatalf("after undo: C=%+v (line %d) D=%+v (line %d)", gc, snap2.Text().OffsetToPoint(gc.Start).Line, gd, snap2.Text().OffsetToPoint(gd.Start).Line)
		}
	})

	t.Run("MoveLineUpMultiCursorEmptyLinesAcrossIdentical", func(t *testing.T) {
		checkLine(t, "a.go", "edit.moveLineUp", "}\n|\n}\n|\n", "|\n}\n|\n}\n")
	})
}
