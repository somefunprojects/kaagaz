package ui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// MUST BE TRUE (the promise: no line is green that is not added; the BOM is
// trimmed before diffing): when a UTF-8 BOM is removed (or added) on line 1
// AND line 2 is modified, diffcore on the raw bytes merges line 1 and line 2
// into one hunk. noBOM strips the BOM and shifts offsets, then drops the
// hunk only if bytes.Equal holds on the whole hunk — which is false because
// line 2 differs. Unchanged line 1 ("package b") therefore stays in the hunk
// and is painted green as added in the context of a nearby live item.
// Checked for both LF and CRLF line endings.
func TestZZTint4BOMAdjacentChangeOvertintsLine1(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	cases := []struct {
		name           string
		oldBOM, newBOM bool
		eol            string
	}{
		{"BOMRemoved_LF", true, false, "\n"},
		{"BOMRemoved_CRLF", true, false, "\r\n"},
		{"BOMAdded_LF", false, true, "\n"},
		{"BOMAdded_CRLF", false, true, "\r\n"},
	}
	pkg := regexp.MustCompile(`first line\s*$`)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			join := func(ls ...string) string { return strings.Join(ls, tc.eol) + tc.eol }
			oldText := join(
				"first line",
				"second old",
				"third keep",
				"fourth GONE b",
				"fifth keep",
			)
			newText := join(
				"first line",
				"second new",
				"third keep",
				"fourth ADDED b",
				"fifth keep",
			)
			if tc.oldBOM {
				oldText = bom + oldText
			}
			if tc.newBOM {
				newText = bom + newText
			}
			r := newTintRigFiles(t, map[string]string{"b/b.txt": oldText}, map[string]string{"b/b.txt": newText}, 1)
			r.toTop()
			// Expand the live item (line 4) upward via Show-more so unchanged line 1
			// ("first line") is painted in its live excerpt across the BOM item above.
			snap := r.w.ReviewComposite()
			for i := range snap.Len() {
				vi := snap.Item(i)
				if vi.Kind == view.TextWindow && vi.Text != nil && vi.Text.Path != "" {
					r.w.rv.code.src.Grow(vi.ID, 3, 0)
				}
			}
			r.w.ReviewList().Rewindow()
			var bad []string
			for i := range 4 {
				r.frame()
				miss, a, rm := r.c.check(r.w, "ADDED b", "GONE b")
				ov, n := r.c.over(r.w, pkg)
				if a == 0 || rm == 0 || n == 0 {
					t.Fatalf("premise: frame %d: %d added rows, %d tinted removed rows, %d package rows painted", i, a, rm, n)
				}
				if len(miss) > 0 {
					bad = append(bad, fmt.Sprintf("frame %d: added row %q unmarked", i, miss[0].text))
				}
				if len(ov) > 0 {
					bad = append(bad, fmt.Sprintf("frame %d: unchanged line 1 painted as added: %q", i, ov))
				}
			}
			if len(bad) > 0 {
				t.Fatal(strings.Join(bad, "\n"))
			}
		})
	}
}
