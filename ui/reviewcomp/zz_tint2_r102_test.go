package reviewcomp

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// makeFiftyKFile builds a 50,000-line file with 5,000 1-line hunks (1 every 10 lines).
func makeFiftyKFile() (oldSrc, newSrc string) {
	const lines = 50_000
	var oldB, newB strings.Builder
	oldB.Grow(lines * 24)
	newB.Grow(lines * 24)
	for i := range lines {
		if i%10 == 5 {
			fmt.Fprintf(&oldB, "old_hunk_line_%05d\n", i)
			fmt.Fprintf(&newB, "new_hunk_line_%05d\n", i)
		} else {
			fmt.Fprintf(&oldB, "ctx_keep_line_%05d\n", i)
			fmt.Fprintf(&newB, "ctx_keep_line_%05d\n", i)
		}
	}
	return oldB.String(), newB.String()
}

// TestZZTint2R102FiftyKFileSingleMarkRefusedAndStepOverBudget:
// On a 50,000-line file with 5,000 parts:
//  1. Step(codeStep, 0) runs newFileTint synchronously on the UI thread across
//     all 5,000 parts in one uninterruptible step (~320,000 ticks, ~10x the
//     frame slice budget codeStep = 32,768).
//  2. Patch (e.g. ticking a single item) calls b.tintFor again from scratch,
//     adds 5,000 * tickPart = 320,000 ticks on item 0 of the 4-item segment,
//     and exceeds PatchBudget = codeStep so Patch refuses ("more work than a
//     frame's slice") and forces a full rebuild for a single tick.
func TestZZTint2R102FiftyKFileSingleMarkRefusedAndStepOverBudget(t *testing.T) {
	const codeStep = 512 * 64 // ui/codeview.go:441

	oldSrc, newSrc := makeFiftyKFile()
	doc, _, bufs := buildReviewDocSplit(t, "huge.txt", oldSrc, newSrc, false)
	if len(doc.Items) != 5000 {
		t.Fatalf("premise: want 5000 items, got %d", len(doc.Items))
	}

	th := tintTheme()
	opts := tintOpts(th)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.PatchBudget = codeStep

	// 1. Sliced build: no single Step may exceed ~2x codeStep ticks.
	src.Begin(doc, opts)
	maxTicks := 0
	var maxStep time.Duration
	for {
		t0 := time.Now()
		done := src.Step(codeStep, 0)
		dt := time.Since(t0)
		if tk := src.Ticks(); tk > maxTicks {
			maxTicks = tk
		}
		if dt > maxStep {
			maxStep = dt
		}
		if done {
			break
		}
	}
	if maxTicks > 2*codeStep {
		t.Errorf("R102 step spike on 50k-line/5000-part file: single Step took %d ticks (%v), budget is %d (%.1fx over)",
			maxTicks, maxStep, codeStep, float64(maxTicks)/float64(codeStep))
	}

	// 2. Single-item mark via Patch: must succeed within PatchBudget.
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), doc.Ledger, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Replace initial doc with sess.Doc() so Since() tracks the mark cleanly.
	doc0 := sess.Doc()
	src.Update(doc0, opts)
	if err := sess.Mark(doc0.Items[0].Content); err != nil {
		t.Fatal(err)
	}
	doc1 := sess.Doc()
	rows, tail, ok := doc1.Since(doc0.Gen())
	if !ok {
		t.Fatal("premise: Since failed after single mark")
	}
	if !src.Patch(doc1, opts, Change{Rows: rows, Tail: tail}) {
		t.Errorf("R102: single-item mark Patch refused on 50k-line/5000-part file (%q) because b.tintFor rebuilt all 5000 parts", src.Refusal())
	}
}

// TestZZTint2R102ShiftedTargetOffSyncScanFreezesUI:
// On a 50,000-line file (~1 MB) with 5,000 parts, when 1 line is prepended on
// disk (shifting all 5,000 parts' TargetOff before the review reloads),
// newFileTint calls findPart -> strings.Index + strings.LastIndex 5,000 times
// synchronously on the UI thread (~10 GB scanned in a single Step).
func TestZZTint2R102ShiftedTargetOffSyncScanFreezesUI(t *testing.T) {
	const codeStep = 512 * 64
	oldSrc, newSrc := makeFiftyKFile()
	doc, _, _ := buildReviewDocSplit(t, "huge.txt", oldSrc, newSrc, false)
	if len(doc.Items) != 5000 {
		t.Fatalf("premise: want 5000 items, got %d", len(doc.Items))
	}
	// Prepend one line on disk so every part's TargetOff misses by len("prepended\n").
	shifted := "prepended\n" + newSrc
	vd := view.NewDocument(shifted, buffer.Options{})
	t.Cleanup(vd.Close)
	bufs := &memBuffers{docs: map[string]*view.Document{"huge.txt": vd}}

	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Begin(doc, tintOpts(th))

	var maxStep time.Duration
	for {
		t0 := time.Now()
		done := src.Step(codeStep, 0)
		if dt := time.Since(t0); dt > maxStep {
			maxStep = dt
		}
		if done || maxStep > 200*time.Millisecond {
			break
		}
	}
	if maxStep > 50*time.Millisecond {
		t.Errorf("R102 UI-thread freeze: single Step on shifted 50k-line/5000-part file took %v (want <50ms)", maxStep)
	}
}
