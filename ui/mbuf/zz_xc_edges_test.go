package mbuf

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Without m.Edges, MB.more calls lv.edges(snap) directly on every frame without
// remember(m.lives, ...). Each edges() walks all lv.same excerpts on the file
// and clipOf allocates a ctx slice of len(r.lives) on every call, making one
// visible item's More() call O(N^2) in time and O(N) allocations (O(N^2) bytes)
// per frame (R102: no frame grows with the number of items/files).
func TestZZXCMoreWithoutEdgesScalesWithItemCount(t *testing.T) {
	const nHits = 200
	var b strings.Builder
	for i := 1; i <= nHits*4+10; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	d := newDisk(map[string]string{"big.go": b.String()})
	m := New(d)
	defer m.Close()
	m.Edges = false

	es := make([]Entry, nHits)
	for i := range nHits {
		ln := i*4 + 2
		es[i] = Entry{
			Key:  fmt.Sprintf("h%d", i),
			Code: &Code{Path: "big.go", Ranges: []Lines{{ln, ln}}, Before: 0, After: 0},
		}
	}
	m.Set(es)

	snap := m.Snapshot()
	docSnap := d.docs["big.go"].Buf.Snapshot()
	var more func(*view.TextItem) (int, int)
	var ti *view.TextItem
	for i := 0; i < snap.Len(); i++ {
		if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.More != nil {
			ti = it.Text
			more = func(x *view.TextItem) (int, int) { return x.More(docSnap) }
			break
		}
	}
	if ti == nil {
		t.Fatal("premise: no text item with More")
	}

	allocs := testing.AllocsPerRun(5, func() {
		more(ti)
	})
	// O(1) per visible item should allocate at most a handful of objects, not O(nHits).
	if allocs > 20 {
		t.Fatalf("one More() call on %d excerpts (Edges=false) made %.0f allocations (grows with N, O(N^2) work per frame)", nHits, allocs)
	}
}
