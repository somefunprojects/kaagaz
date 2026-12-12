package reviewcomp

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// abSettle is settle as ui/codeview.go runs it: SettleTints, then the
// Patch it asks for, and where that Patch refuses, the review built whole
// (Update).
func abSettle(t *testing.T, src *Source, doc *reviewdoc.Doc, opts Options) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		names := src.SettleTints()
		if len(names) > 0 && !src.Patch(doc, opts, Change{Tail: -1, Names: names}) {
			src.Update(doc, opts)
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

func (r *cbrRig) abSettle() {
	r.t.Helper()
	abSettle(r.t, r.patched, r.doc, r.opts)
	abSettle(r.t, r.whole, r.doc, r.opts)
}

// TestZZApproxBinRestate restates TestZZCrlfBinRevApproxToBinary with a
// settle that builds whole where the settle's Patch refuses, as the ui
// does: a3.go (unsaved edits, live at MaxFiles 3) has a verified fallback
// diff ("diff approximate, line endings changed"), then turns binary: no
// badge, patched and rebuilt, before and after the tints settle.
func TestZZApproxBinRestate(t *testing.T) {
	withDiff(t, replaceAll)
	r := cbrSeven(t)
	r.write("a3.go", cbrChangedCRLF(3), cbrChangedCRLF(3))
	r.abSettle()
	got := cbrBadges(r.whole.Current(), "a3.go")
	if len(got) != 1 || !strings.HasPrefix(got[0], "diff approximate") {
		t.Fatalf("premise: a3.go head badges %q, want diff approximate", got)
	}
	r.want("premise", "a3.go", got)
	r.write("a3.go", badgeBody(3, "binary"), badgeBody(3, "binary"))
	r.wantBadges("binary, before settle (diffs off the UI goroutine)", "a3.go", []string{""})
	r.abSettle()
	r.want("binary, settled", "a3.go", []string{""})
}
