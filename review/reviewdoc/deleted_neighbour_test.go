package reviewdoc

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

func TestOtherRemovedCovers(t *testing.T) {
	idA := ContentID{1}
	idB := ContentID{2}
	idC := ContentID{3}
	built := []*Item{
		{
			Content: idA,
			NewPath: "a.go",
			Excerpts: []Excerpt{{
				Kind: changeset.KindHunk,
				Path: "a.go",
				Parts: []Part{{
					Lines:   true,
					BaseOff: 0,
					Old:     []byte("\xef\xbb\xbfgone1\n"), // [0, 9), pure deletion at BOM start
				}},
			}},
		},
		{
			Content: idB,
			NewPath: "a.go",
			Excerpts: []Excerpt{{
				Kind: changeset.KindHunk,
				Path: "a.go",
				Parts: []Part{{
					Lines:   true,
					BaseOff: 9,
					Old:     []byte("gone2\n"), // [9, 15), pure deletion contiguous with idA
				}},
			}},
		},
		{
			Content: idC,
			NewPath: "a.go",
			Excerpts: []Excerpt{{
				Kind: changeset.KindHunk,
				Path: "a.go",
				Parts: []Part{{
					Lines:   true,
					BaseOff: 15,
					Old:     []byte("oldC\n"), // [15, 20), replacement (Pure=false)
					New:     []byte("newC\n"),
				}},
			}},
		},
	}
	spans, baseRems := buildTargetSpans(built)
	d := &Doc{fr: &frame{spans: spans, baseRems: baseRems}}

	// Exact tiling of contiguous pure deletions [0, 15) is covered for idC;
	// partial/drifted subspans (not starting and ending on whole-part boundaries)
	// return false so drifted blocks fall back to painting rather than hiding rows.
	if !d.OtherRemovedCovers("a.go", 0, 15, idC, true) {
		t.Error("expected [0, 15) tiled by pure deletions for idC")
	}
	if d.OtherRemovedCovers("a.go", 3, 15, idC, true) {
		t.Error("drifted subspan [3, 15) must not match partial part [0, 9)")
	}
	if d.OtherRemovedCovers("a.go", 0, 12, idC, true) {
		t.Error("drifted subspan [0, 12) must not match partial part [9, 15)")
	}
	// Self is excluded: [0, 15) is NOT wholly covered by other items for idA or idB.
	if d.OtherRemovedCovers("a.go", 0, 15, idA, true) {
		t.Error("idA must not treat its own span as another item's pure deletion")
	}
	if !d.OtherRemovedCovers("a.go", 9, 15, idA, true) {
		t.Error("expected [9, 15) covered by idB for idA")
	}
	// Replacement [15, 20) counts only when pureOnly=false.
	if d.OtherRemovedCovers("a.go", 15, 20, idA, true) {
		t.Error("replacement [15, 20) must not count when pureOnly=true")
	}
	if !d.OtherRemovedCovers("a.go", 15, 20, idA, false) {
		t.Error("replacement [15, 20) must count when pureOnly=false")
	}
	// Extra post-load bytes past 20 are not covered.
	if d.OtherRemovedCovers("a.go", 15, 25, idA, false) {
		t.Error("uncovered tail [20, 25) must return false")
	}
	// Unknown file and empty span return false.
	if d.OtherRemovedCovers("other.go", 0, 9, idC, false) || d.OtherRemovedCovers("a.go", 9, 9, idC, false) {
		t.Error("unknown file or empty span must return false")
	}
}
