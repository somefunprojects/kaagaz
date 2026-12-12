package wire

import (
	"reflect"
	"testing"
)

// HitCols gives, per ref of HitRefs, its line's hits' columns in the
// answer's order; a ref with a column not in bytes gets none; refs left
// out (external, stale) give none.
func TestHitCols(t *testing.T) {
	v := LookupResult{Groups: []HitGroup{
		{Group: "code", Hits: []LookupHit{{Path: "a.go", Line: 3, Col: 5}, {Path: "b.go", Line: 1, Col: 2}, {Path: "x.go", Line: 1, Col: 1, Stale: true}}},
		{Group: "strings and comments", Hits: []LookupHit{{Path: "a.go", Line: 3, Col: 20}, {Path: "b.go", Line: 1, Col: 9, ColsUnconverted: true}, {Path: "c.go", Line: 2, Col: 4}}},
	}}
	refs, _ := HitRefs(v)
	got := HitCols(v, refs)
	want := [][]int{{5, 20}, nil, {4}}
	if len(refs) != 3 || !reflect.DeepEqual(got, want) {
		t.Fatalf("refs %v, cols %v, want %v", refs, got, want)
	}
}
