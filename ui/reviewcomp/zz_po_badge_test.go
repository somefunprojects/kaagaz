package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func badgeInHead(snap *Snapshot, path string) string {
	for _, cell := range fileHeadCells(snap, path) {
		switch cell {
		case "line endings changed", "byte order mark changed", "line endings and byte order mark changed":
			return cell
		}
	}
	return ""
}

// TestZZPOCopyBadgeAgreesWithPaintedCopy checks that copyBadge (unpainted
// past-cap file header badge) agrees with the painted copy's diffFile badge,
// and that partial-CRLF past-cap files do not permanently lose their badge.
func TestZZPOCopyBadgeAgreesWithPaintedCopy(t *testing.T) {
	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"

	t.Run("partial_crlf_only_past_cap_never_shows_badge", func(t *testing.T) {
		// Mixed-ending file whose LF lines became CRLF (no text change).
		// Live files show "line endings changed". Under paint-only, copyBadge
		// returns "" (both sides contain "\r\n"), canTintCopy rejects the
		// EndingsChanged cause -> fallbackCopy (no EnsureDoc, no fileTint),
		// and badgeTint no longer builds a copy tint — so the badge NEVER shows,
		// not even after paint!
		oldMixed := "a\r\nb\nc\n"
		newCRLF := "a\r\nb\r\nc\r\n"

		// Control: verify live file shows the badge.
		docLive := buildReviewDocWithDeletes(t,
			map[string]string{"z_mixed.md": oldMixed},
			map[string]string{"z_mixed.md": newCRLF},
		)
		dMixed, err := view.NewDocumentBytes([]byte(newCRLF), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(dMixed.Close)
		srcLive := New(&memBuffers{docs: map[string]*view.Document{"z_mixed.md": dMixed}})
		t.Cleanup(srcLive.Close)
		optsLive := tintOpts(tintTheme())
		srcLive.Update(docLive, optsLive)
		if names := srcLive.SettleTints(); len(names) > 0 {
			srcLive.Patch(docLive, optsLive, Change{Tail: -1, Names: names})
		}
		want := badgeInHead(srcLive.Current(), "z_mixed.md")
		if want != "line endings changed" {
			t.Fatalf("premise: live partial-CRLF file badge = %q, want %q", want, "line endings changed")
		}

		// Now put z_mixed.md past MaxFiles=1.
		docPast := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.go": capOld, "z_mixed.md": oldMixed},
			map[string]string{"a_cap.go": capNew, "z_mixed.md": newCRLF},
		)
		dCap := view.NewDocument(capNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		srcPast := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_mixed.md": dMixed}})
		t.Cleanup(srcPast.Close)
		optsPast := tintOpts(tintTheme())
		optsPast.MaxFiles = 1
		srcPast.Update(docPast, optsPast)

		// Paint every text item of z_mixed.md if it has EnsureDoc, then settle tints.
		for _, it := range findFileTextItems(srcPast.Current(), "z_mixed.md") {
			if it.Text.Doc == nil && it.Text.EnsureDoc != nil {
				it.Text.EnsureDoc()
			}
		}
		if names := srcPast.SettleTints(); len(names) > 0 {
			srcPast.Patch(docPast, optsPast, Change{Tail: -1, Names: names})
		}
		got := badgeInHead(srcPast.Current(), "z_mixed.md")
		if got != want {
			t.Fatalf("past-cap partial-CRLF file never shows badge even after paint: got %q, want %q", got, want)
		}
	})

	t.Run("large_crlf_flip_with_edit_past_cap_never_shows_badge", func(t *testing.T) {
		// >128 KiB past-cap file with full LF->CRLF flip plus 1 edited line:
		// copyBadge skips diffcore.Diff past tintSyncMax (written limit: "larger
		// copies show their badge once painted and settled"), but canTintCopy
		// rejects EndingsChanged -> fallbackCopy (no EnsureDoc, no fileTint), so
		// the badge NEVER appears even after paint and SettleTints.
		var oldB, newB strings.Builder
		for i := range 2000 {
			fmt.Fprintf(&oldB, "line %04d padding padding padding padding\n", i)
			if i == 1000 {
				fmt.Fprintf(&newB, "EDITED %04d padding padding padding padding\r\n", i)
			} else {
				fmt.Fprintf(&newB, "line %04d padding padding padding padding\r\n", i)
			}
		}
		docPast := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.go": capOld, "z_big_crlf.md": oldB.String()},
			map[string]string{"a_cap.go": capNew, "z_big_crlf.md": newB.String()},
		)
		dCap := view.NewDocument(capNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		dBig, err := view.NewDocumentBytes([]byte(newB.String()), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(dBig.Close)
		srcPast := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_big_crlf.md": dBig}})
		t.Cleanup(srcPast.Close)
		optsPast := tintOpts(tintTheme())
		optsPast.MaxFiles = 1
		srcPast.Update(docPast, optsPast)

		for _, it := range findFileTextItems(srcPast.Current(), "z_big_crlf.md") {
			if it.Text.Doc == nil && it.Text.EnsureDoc != nil {
				it.Text.EnsureDoc()
			}
		}
		if names := srcPast.SettleTints(); len(names) > 0 {
			srcPast.Patch(docPast, optsPast, Change{Tail: -1, Names: names})
		}
		got := badgeInHead(srcPast.Current(), "z_big_crlf.md")
		if got != "line endings changed" {
			t.Fatalf("past-cap >128 KiB CRLF-flip+edit file never shows badge even after paint: got %q, want %q", got, "line endings changed")
		}
	})
}
