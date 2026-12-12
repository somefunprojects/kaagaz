package rowtree

import "testing"

func TestResetRowHeights(t *testing.T) {
	tr := New(1000, 20)
	tr = tr.SetWrap(5, 3)
	tr = tr.SetRowHeight(5, 34)
	tr = tr.SetRowHeight(10, 28)
	tr = tr.Fold(20, 30)
	tr, bid := tr.AddBlock(15, Below, 0, 50)
	if tr.Err() != nil {
		t.Fatalf("setup err: %v", tr.Err())
	}

	got := tr.ResetRowHeights()
	if got.Err() != nil {
		t.Fatalf("ResetRowHeights err: %v", got.Err())
	}
	// Custom row heights reset to default (20), wraps/folds/blocks preserved.
	if info := got.Line(5); info.RowHeight != 20 || info.Rows != 3 {
		t.Fatalf("line 5: got %+v, want RowHeight=20 Rows=3", info)
	}
	if info := got.Line(10); info.RowHeight != 20 || info.Rows != 1 {
		t.Fatalf("line 10: got %+v, want RowHeight=20 Rows=1", info)
	}
	if !got.Line(25).Hidden {
		t.Fatal("fold was lost by ResetRowHeights")
	}
	if b, ok := got.Block(bid); !ok || b.Height != 50 {
		t.Fatalf("block lost or resized: ok=%v b=%+v", ok, b)
	}
	// Changing default row height now scales every line cleanly.
	zoomed := got.SetDefaultRowHeight(30)
	if zoomed.Line(5).RowHeight != 30 || zoomed.Line(10).RowHeight != 30 {
		t.Fatalf("after SetDefaultRowHeight(30): line 5=%v line 10=%v", zoomed.Line(5).RowHeight, zoomed.Line(10).RowHeight)
	}
}
