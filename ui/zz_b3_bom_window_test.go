package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// The front's ruling: one rule on raw bytes, the change set's first 8000.
// A UTF-8 file with a BOM and a NUL at raw byte 8001 is text to the change
// set and to the review's tint (fileTint.setBase, raw), so the review
// paints its lines. The file tab's change marks (R117 A: the same diff)
// read the base through chgText, which trims the BOM first, so its 8000
// reach raw byte 8002 and see the NUL: the file tab shows no change marks
// for a file the review paints.
func TestZZB3BOMWindowFileTabAgreesWithReview(t *testing.T) {
	raw := []byte("\xef\xbb\xbf")
	for len(raw) < 8001 {
		raw = append(raw, "abcdefghijklmnopqrstuvwxyz\n"...)
	}
	raw = append(raw[:8001], 0)
	raw = append(raw, "\ntail\n"...)
	if changeset.IsBinary(raw) {
		t.Fatal("premise: the NUL at raw 8001 is past the change set's 8000")
	}
	if _, none := chgText(raw); none {
		t.Errorf("file tab: chgText says the base has no text to mark; the change set and the review call the same bytes text")
	}
}
