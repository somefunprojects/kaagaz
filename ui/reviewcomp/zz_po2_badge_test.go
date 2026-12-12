package reviewcomp

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// settle runs SettleTints and the Patch it asks for until no tint is busy.
func settle(t *testing.T, src *Source, doc *reviewdoc.Doc, opts Options) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		names := src.SettleTints()
		if len(names) > 0 {
			src.Patch(doc, opts, Change{Tail: -1, Names: names})
		}
		if !src.TintsBusy() && len(names) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("premise: tints never settled")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestZZPO2EditHeavyCRLFFlipPastCapKeepsBadge: a 128 KiB file whose lines
// all went LF -> CR-LF and every third line was edited. Live (diffFile, as a
// tint off the UI goroutine), its head says "line endings changed". Past
// MaxFiles, copyBadge's diff runs out of tintSyncCost and says nothing;
// ui/DECISIONS.md says such a copy shows its badge "once painted and
// settled". It never does: its ending-changed parts fail canTintCopy, the
// item is a fallback copy with no EnsureDoc and no fileTint, so badgeOf
// falls back to copyBadge for good. A repo-wide renormalize with edits is
// the case where the badge matters most. (Not new in 8dd26522a: the
// round-1 "large CR-LF flip + edit" finding, moved from a size limit to a
// cost limit.)
//
// Promise: the EOL/BOM badge of a past-cap copy agrees with the live file's,
// at the latest once the copy is painted and settled.
func TestZZPO2EditHeavyCRLFFlipPastCapKeepsBadge(t *testing.T) {
	var oldB, newB strings.Builder
	for i := 0; oldB.Len() < 128<<10; i++ {
		fmt.Fprintf(&oldB, "line %07d padding padding padding\n", i)
		if i%3 == 0 {
			fmt.Fprintf(&newB, "EDIT %07d padding padding padding\r\n", i)
		} else {
			fmt.Fprintf(&newB, "line %07d padding padding padding\r\n", i)
		}
	}
	oldS, newS := oldB.String(), newB.String()

	dLive, err := view.NewDocumentBytes([]byte(newS), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dLive.Close)
	// the live file's (and a painted tint's) badge: diffFile off the UI
	// goroutine, cost 0
	var tb fileTint
	if !tb.setBase([]byte(oldS)) {
		t.Fatal("premise: base is text")
	}
	r := diffFile(context.Background(), tb.base, tb.baseBOM, tb.baseCRs, dLive.Buf.Snapshot(), 0)
	if r == nil || r.badge != "line endings changed" {
		t.Fatalf("premise: diffFile badge = %+v, want %q", r, "line endings changed")
	}
	want := r.badge

	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"a_cap.go": capOld, "z_flip.txt": oldS},
		map[string]string{"a_cap.go": capNew, "z_flip.txt": newS},
	)
	dCap := view.NewDocument(capNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_flip.txt": dLive}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	src.Update(doc, opts)
	painted := 0
	for _, it := range findFileTextItems(src.Current(), "z_flip.txt") {
		if it.Text.Doc == nil && it.Text.EnsureDoc != nil && it.Text.EnsureDoc() != nil {
			painted++
		}
	}
	settle(t, src, doc, opts)
	if got := badgeInHead(src.Current(), "z_flip.txt"); got != want {
		t.Fatalf("past-cap edit-heavy CR-LF flip: badge %q after painting %d items and settling, want %q as live", got, painted, want)
	}
}
