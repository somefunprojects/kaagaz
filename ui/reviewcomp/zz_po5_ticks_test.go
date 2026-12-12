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

// TestZZPO5BOMChanged19MiBCopyBlowsSliceAndRefusesMarkPatch: copyBadge runs
// utf8.Valid over both full sides synchronously inside fileHead whenever the
// BOM prefix differs and adds scanned/128 ticks to b.ticks. On a 2-item 19 MiB
// BOM-changed past-cap copy:
//  1. A single Step(codeStep, 0) slice spikes to ~311k ticks (~9.5x codeStep).
//  2. Marking 1 item calls Patch with PatchBudget = codeStep: row 0 charges
//     ~311k ticks in badgeOf -> copyBadge, so row 1 hits overBudget() and
//     refuses the single-item mark Patch ("more work than a frame's slice").
//  3. When the 19 MiB BOM-changed copy contains valid multi-byte UTF-8, the
//     uninterruptible utf8.Valid scan over 38 MiB exceeds a 16 ms UI frame.
//
// Promise (R102): one build slice stays near codeStep (and under 16 ms), and
// marking one item in a 2-item past-cap copy patches in place within
// PatchBudget = codeStep.
func TestZZPO5BOMChanged19MiBCopyBlowsSliceAndRefusesMarkPatch(t *testing.T) {
	const codeStep = 512 * 64 // ui.codeStep = 32768
	const targetBytes = 19 << 20
	const B = "\xef\xbb\xbf"

	makePair := func(unit string) (string, string) {
		n := targetBytes / len(unit)
		oldS := strings.Repeat(unit, n)
		var nb strings.Builder
		nb.Grow(len(oldS) + 128)
		nb.WriteString(B)
		for i := range n {
			if i == 100 || i == n-100 {
				fmt.Fprintf(&nb, "EDITED_LINE_%07d_01234567890123456789\n", i)
			} else {
				nb.WriteString(unit)
			}
		}
		return oldS, nb.String()
	}

	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"

	t.Run("ascii_19MiB_bom_step_and_mark_patch", func(t *testing.T) {
		oldS, newS := makePair("0123456789012345678901234567890123456789\n")
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.go": capOld, "z_big.txt": oldS},
			map[string]string{"a_cap.go": capNew, "z_big.txt": newS},
		)
		sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), doc.Ledger, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		doc0 := sess.Doc()
		var zItems []*reviewdoc.Item
		for _, it := range doc0.Items {
			if it.NewPath == "z_big.txt" {
				zItems = append(zItems, it)
			}
		}
		if len(zItems) < 2 {
			t.Fatalf("premise: want >= 2 items in z_big.txt, got %d", len(zItems))
		}
		if err := sess.Mark(zItems[0].Content); err != nil {
			t.Fatal(err)
		}
		doc1 := sess.Doc()
		rows, tail, ok := doc1.Since(doc0.Gen())
		if !ok {
			t.Fatal("premise: Since failed after single mark")
		}

		dCap := view.NewDocument(capNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
		t.Cleanup(src.Close)
		src.PatchBudget = codeStep
		opts := tintOpts(tintTheme())
		opts.MaxFiles = 1

		// 1. Sliced build spike check.
		src.Begin(doc0, opts)
		maxTicks := 0
		var longest time.Duration
		for {
			st := time.Now()
			done := src.Step(codeStep, 0)
			if dt := time.Since(st); dt > longest {
				longest = dt
			}
			if tk := src.Ticks(); tk > maxTicks {
				maxTicks = tk
			}
			if done {
				break
			}
		}
		if maxTicks > 2*codeStep {
			t.Errorf("R102 slice spike on 19 MiB BOM-changed past-cap copy: single Step took %d ticks (%v), budget is %d (%.1fx over)",
				maxTicks, longest, codeStep, float64(maxTicks)/float64(codeStep))
		}

		// 2. Single-item mark Patch check.
		if !src.Patch(doc1, opts, Change{Rows: rows, Tail: tail}) {
			t.Errorf("single-item mark Patch refused on 2-item 19 MiB BOM-changed past-cap copy (%q; ticks=%d, PatchBudget=%d)",
				src.Refusal(), src.Ticks(), codeStep)
		}
	})

	t.Run("multibyte_utf8_19MiB_bom_slice_over_16ms", func(t *testing.T) {
		// Valid 3-byte UTF-8 text (not binary, valid UTF-8): utf8.Valid cannot
		// use its 8-byte ASCII fast path and runs byte-by-byte over ~38 MiB.
		oldS, newS := makePair("あいうえおかきくけこさしすせそ\n")
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.go": capOld, "z_utf8.txt": oldS},
			map[string]string{"a_cap.go": capNew, "z_utf8.txt": newS},
		)
		dCap := view.NewDocument(capNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
		t.Cleanup(src.Close)
		opts := tintOpts(tintTheme())
		opts.MaxFiles = 1

		src.Begin(doc, opts)
		maxTicks := 0
		var longest time.Duration
		for {
			st := time.Now()
			done := src.Step(codeStep, 0)
			if dt := time.Since(st); dt > longest {
				longest = dt
			}
			if tk := src.Ticks(); tk > maxTicks {
				maxTicks = tk
			}
			if done {
				break
			}
		}
		if longest > 16*time.Millisecond {
			t.Errorf("R102 UI-frame stall on 19 MiB multi-byte UTF-8 BOM-changed copy: longest Step took %v (want <= 16ms; ticks=%d)",
				longest, maxTicks)
		}
	})
}
