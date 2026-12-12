package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZPO3CopyBadgeFalsePositivesDisagreeWithLive: copyBadge compares whole-file
// eolKind across the two sides instead of checking unchanged lines as diffFile
// does. Outside the written mixed-on-both-sides limit, it falsely badges
// past-cap copies whose unchanged lines all kept their endings (live files show
// no badge): pure->mixed (adding or editing a line with CRLF), mixed->pure
// (deleting or editing the differing line), single-line edit with ending
// change, no-final-newline gaining CRLF, and lone CR turning into CRLF.
//
// In addition, when a paintable pure->mixed past-cap copy IS painted and
// settled, its fileTint computes badge "" which equals the initial
// fileTint.saidBadge (""), so SettleTints never repatches the header and the
// false "line endings changed" badge stays permanently.
//
// Promise: a past-cap copy's EOL/BOM badge agrees with the live file's
// (diffFile) except for the documented mixed-on-both-sides limit.
func TestZZPO3CopyBadgeFalsePositivesDisagreeWithLive(t *testing.T) {
	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"

	cases := []struct {
		name string
		oldS string
		newS string
	}{
		{"pure_to_mixed_added_crlf_line", "a\nb\nc\n", "a\nb\nc\nd\r\n"},
		{"pure_to_mixed_edited_crlf_line", "a\nb\nc\n", "a\nb\nC\r\n"},
		{"mixed_to_pure_deleted_crlf_line", "a\nb\nold\r\n", "a\nb\n"},
		{"mixed_to_pure_edited_crlf_line", "a\nb\nold\r\n", "a\nb\nNEW\n"},
		{"single_line_edited_with_ending_change", "old\n", "new\r\n"},
		{"no_final_nl_added_crlf", "a\nb", "a\nb\r\n"},
		{"lone_cr_to_crlf", "a\rb\n", "a\r\nb\n"},
		{"pure_to_mixed_paintable_stays_stale_after_paint", "a\nb\nc\nd\ne\nf\ng\nh\n", "a\nB\nc\nd\ne\nf\ng\nh\nADDED\r\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dLive, err := view.NewDocumentBytes([]byte(tc.newS), buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(dLive.Close)

			docLive := buildReviewDocWithDeletes(t,
				map[string]string{"z_file.txt": tc.oldS},
				map[string]string{"z_file.txt": tc.newS},
			)
			srcLive := New(&memBuffers{docs: map[string]*view.Document{"z_file.txt": dLive}})
			t.Cleanup(srcLive.Close)
			optsLive := tintOpts(tintTheme())
			srcLive.Update(docLive, optsLive)
			settle(t, srcLive, docLive, optsLive)
			want := badgeInHead(srcLive.Current(), "z_file.txt")
			if want != "" {
				t.Fatalf("premise: live file badge = %q, want empty (unchanged lines kept their endings)", want)
			}

			docPast := buildReviewDocWithDeletes(t,
				map[string]string{"a_cap.go": capOld, "z_file.txt": tc.oldS},
				map[string]string{"a_cap.go": capNew, "z_file.txt": tc.newS},
			)
			dCap := view.NewDocument(capNew, buffer.Options{})
			t.Cleanup(dCap.Close)
			srcPast := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_file.txt": dLive}})
			t.Cleanup(srcPast.Close)
			optsPast := tintOpts(tintTheme())
			optsPast.MaxFiles = 1
			srcPast.Update(docPast, optsPast)

			unpainted := badgeInHead(srcPast.Current(), "z_file.txt")
			paintedCount := 0
			for _, it := range findFileTextItems(srcPast.Current(), "z_file.txt") {
				if it.Text.Doc == nil && it.Text.EnsureDoc != nil && it.Text.EnsureDoc() != nil {
					paintedCount++
				}
			}
			settle(t, srcPast, docPast, optsPast)
			afterPaint := badgeInHead(srcPast.Current(), "z_file.txt")

			if unpainted != want || afterPaint != want {
				t.Fatalf("%s: past-cap badge unpainted=%q afterPaint=%q (painted %d items), want %q as live",
					tc.name, unpainted, afterPaint, paintedCount, want)
			}
		})
	}
}
