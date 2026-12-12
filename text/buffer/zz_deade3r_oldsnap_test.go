package buffer_test

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

const deade3rGolden = "testdata/zz_deade3r_oldsnap.golden"

// rev3-dead-e: position queries on snapshots kept from long ago (more than
// two re-stamps behind the head) and on the head, after thousands of edits
// (some stale, rebased), adds, removes and collapses, answer what d04aab8d's
// marker.Set.Query answered (golden written by this test there). Ties at
// one Start are compared in ID order (the old tree left them unordered).
func TestZZDeadE3ROldSnapshotQueryMatchesD04(t *testing.T) {
	r := rand.New(rand.NewPCG(31, 0xdeade3))
	b := buffer.New(rope.FromString(strings.Repeat("abc\ndé😀\r\n", 30)), buffer.Options{})
	layers := []marker.Layer{marker.LayerComment, marker.LayerComment, marker.LayerComment + 1}
	var ids []marker.ID
	add := func() {
		n := b.Snapshot().Text().Len()
		a := r.IntN(n + 1)
		e := a
		if r.IntN(3) > 0 {
			e = min(n, a+r.IntN(20))
		}
		mk, err := b.AddMarker(marker.Spec{Start: a, End: e, Layer: layers[r.IntN(len(layers))],
			Stick: marker.Stickiness(r.IntN(4)), OnDelete: []marker.OnDelete{marker.Shrink, marker.Collapse, marker.Collapse}[r.IntN(3)]})
		if err == nil {
			ids = append(ids, mk.ID)
		}
	}
	for range 60 {
		add()
	}
	var kept []*buffer.Snapshot
	var old []*buffer.Snapshot
	for i := range 2600 {
		s := b.Snapshot()
		base := s
		if len(old) > 0 && r.IntN(10) == 0 {
			base = old[r.IntN(len(old))] // a stale edit, rebased
		}
		n := base.Text().Len()
		a := r.IntN(n + 1)
		e := min(n, a+r.IntN(6))
		txt := []string{"", "x", "\n", "é"}[r.IntN(4)]
		if a == e && txt == "" {
			txt = "y"
		}
		cs, err := change.New(n, change.Replace{Start: a, End: e, Text: txt})
		if err != nil {
			t.Fatal(err)
		}
		b.Apply(buffer.Tx{Base: base.Rev(), Changes: cs})
		old = append(old, b.Snapshot())
		if len(old) > 8 {
			old = old[1:]
		}
		switch {
		case i%400 == 17:
			kept = append(kept, b.Snapshot())
		case i%97 == 5:
			add()
		case i%151 == 9 && len(ids) > 0:
			b.RemoveMarker(ids[r.IntN(len(ids))])
		}
		if i%500 == 499 {
			time.Sleep(20 * time.Millisecond) // let a re-stamp land
		}
	}
	kept = append(kept, b.Snapshot())
	var got []string
	for _, s := range kept {
		n := s.Text().Len()
		for q := range 25 {
			a := r.IntN(n + 1)
			e := a + r.IntN(40)
			if q == 0 {
				a, e = 0, n
			}
			for _, l := range layers[1:] {
				var ms []marker.Mark
				for m := range deade3rQuery(s, l, a, e) {
					ms = append(ms, m)
				}
				slices.SortFunc(ms, func(x, y marker.Mark) int { return cmp.Or(cmp.Compare(x.Start, y.Start), cmp.Compare(x.ID, y.ID)) })
				var sb strings.Builder
				fmt.Fprintf(&sb, "rev %d layer %d [%d,%d]:", s.Rev(), l, a, e)
				for _, m := range ms {
					fmt.Fprintf(&sb, " %d:%d-%d/%v", m.ID, m.Start, m.End, m.Deleted)
				}
				got = append(got, sb.String())
			}
		}
	}
	if os.Getenv("ZZ_DEADE3R_WRITE") != "" {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(deade3rGolden, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(deade3rGolden)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(want) != len(got) {
		t.Fatalf("golden has %d lines, got %d", len(want), len(got))
	}
	bad := 0
	for i := range got {
		if got[i] != want[i] {
			bad++
			if bad <= 3 {
				t.Errorf("differs from d04aab8d:\n got %s\nwant %s", got[i], want[i])
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d queries differ", bad, len(got))
	}
}

// rev3-dead-e: one move line's query with 3 000 comment markers whose
// stamps are 1 023 entries behind (no re-stamp yet) stays under a frame
// (16 ms), the worst a key press may cost here.
func TestZZDeadE3RQueryCostUnderAFrame(t *testing.T) {
	loadbudget.Watch(t)
	b := buffer.New(rope.FromString(strings.Repeat("line of text\n", 3000)), buffer.Options{})
	for i := range 3000 {
		if _, err := b.AddMarker(marker.Spec{Start: i * 13, End: i*13 + 4, Layer: marker.LayerComment, OnDelete: marker.Collapse}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 1023 {
		s := b.Snapshot()
		cs, _ := change.New(s.Text().Len(), change.Replace{Start: (i * 37) % s.Text().Len(), End: (i * 37) % s.Text().Len(), Text: "x"})
		b.Apply(buffer.Tx{Base: s.Rev(), Changes: cs})
	}
	s := b.Snapshot()
	best := time.Hour
	for range 5 {
		t0 := time.Now()
		for range deade3rQuery(s, marker.LayerComment, 13*1500, 13*1502) {
		}
		best = min(best, time.Since(t0))
	}
	t.Logf("one query: %v", best)
	if best > loadbudget.Budget(16*time.Millisecond) {
		t.Errorf("one move line's query took %v with 3000 markers 1023 entries behind (a frame is 16ms)", best)
	}
}
