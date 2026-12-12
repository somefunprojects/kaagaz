package ui

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZLoneCRR2RemovedLinesBelowLoneCRBeforeCRLF: chgDiffBytes diffs
// changeset.LoneCRLines(base), so chgState.baseLines stores 0-based line
// ranges in LoneCRLines coordinates (where "\r\r\n" is two lines).
// chgState.baseLineStrings lazily builds bytetext.New(c.base) on LFOnly bytes
// WITHOUT LoneCRLines (where "\r\r\n" became "\r\n", one line).
//
// As a result, expanding in-place removed lines in a file tab below "\r\r\n"
// (a pure regression vs editor):
//   - shows untouched lines as removed and hides actual removed lines;
//   - returns nil (loses the removed lines completely) at EOF;
//   - when the empty CRLF line of "\r\r\n" is deleted, displays the untouched
//     line below it as the removed line.
func TestZZLoneCRR2RemovedLinesBelowLoneCRBeforeCRLF(t *testing.T) {
	cases := []struct {
		name     string
		baseRaw  string
		nowRaw   string
		wantRows []string
	}{
		{
			name:     "delete_two_lines_below_r_rn_shows_exact_removed_lines",
			baseRaw:  "a\r\r\nold1\nold2\nkeep\n",
			nowRaw:   "a\r\r\nkeep\n",
			wantRows: []string{"old1", "old2"},
		},
		{
			name:     "delete_last_line_below_r_rn_not_lost",
			baseRaw:  "a\r\r\nold\n",
			nowRaw:   "a\r\r\n",
			wantRows: []string{"old"},
		},
		{
			name:     "delete_empty_crlf_after_lone_cr_shows_empty_not_untouched_next",
			baseRaw:  "a\r\r\nb\n",
			nowRaw:   "a\rb\n",
			wantRows: []string{""},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base, none := chgText([]byte(tc.baseRaw))
			if none {
				t.Fatal("premise: base is text")
			}
			b, err := buffer.Open(bytes.NewReader([]byte(tc.nowRaw)), buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			_, baseLines, ok := chgDiffSnap(context.Background(), base, b.Snapshot())
			if !ok || len(baseLines) != 1 {
				t.Fatalf("ok=%v baseLines=%v, want 1 removed hunk", ok, baseLines)
			}
			c := chgState{base: base}
			got := c.baseLineStrings(baseRange{start: baseLines[0][0], end: baseLines[0][1]})
			if !slices.Equal(got, tc.wantRows) {
				t.Errorf("baseLineStrings(%v) = %q, want %q", baseLines[0], got, tc.wantRows)
			}
		})
	}
}
