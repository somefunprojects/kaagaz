package reviewcomp

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// R117 A, open question 6 (cost): no per-frame whole-file work beyond one
// diff per revision. BaseBlocks is asked per visible item per frame (the
// List's Marks: ui baseMarks), and for every removed run the diff paints
// that is no focus's (a run removed since the load) it walks the base
// file from its first byte to the run's base line (baseRows), every call.
// The same edit near the end of a 500-line and a 50,000-line file: one
// BaseBlocks call should not cost ~100x more on the larger file.
func TestZZR117LastBaseBlocksScanWholeBasePerCall(t *testing.T) {
	per := func(n int) time.Duration {
		var ob, nb strings.Builder
		for i := range n {
			fmt.Fprintf(&ob, "line %d\n", i)
			if i == n-10 {
				nb.WriteString("changed\n")
			} else {
				fmt.Fprintf(&nb, "line %d\n", i)
			}
		}
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", ob.String(), nb.String(), false)
		src := New(bufs)
		t.Cleanup(src.Close)
		src.Update(doc, tintOpts(tintTheme()))
		// after the load, the line below the changed one is deleted too:
		// the diff's removed run (two rows) is no longer the focus's (one)
		bs := vd.Buf.Snapshot()
		gone := fmt.Sprintf("line %d\n", n-9)
		i := strings.Index(bs.Text().String(), gone)
		ch, err := change.New(bs.Text().Len(), change.Replace{Start: i, End: i + len(gone)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
			t.Fatal(err)
		}
		cur := src.Current()
		var id view.ItemID
		for k := range cur.Len() {
			if it := cur.Item(k); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == vd {
				id = it.ID
			}
		}
		lv := cur.liveOf(id)
		if lv == nil {
			t.Fatal("premise: no live excerpt of f.txt")
		}
		snap := vd.Buf.Snapshot()
		bbs := lv.baseBlocks(snap)
		painted := false
		for _, b := range bbs {
			painted = painted || b.Key >= keyRemoved
		}
		if !painted {
			t.Fatalf("premise (n=%d): no removed run of the diff's own in the window (%d blocks)", n, len(bbs))
		}
		var ds []time.Duration
		for range 9 {
			t0 := time.Now()
			for range 50 {
				lv.baseBlocks(snap)
			}
			ds = append(ds, time.Since(t0)/50)
		}
		slices.Sort(ds)
		return ds[len(ds)/2]
	}
	small, big := per(500), per(50000)
	t.Logf("BaseBlocks per call: 500 lines %v, 50000 lines %v", small, big)
	if big > 20*small && big > 50*time.Microsecond {
		t.Errorf("BaseBlocks of one item costs %v on a 50,000-line file against %v on 500 lines: a walk of the whole base per call, asked per visible item per frame", big, small)
	}
}
