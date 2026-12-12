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

// TestZZPO3Single20MiBCopyBlowsBuildSlice: badgeOf runs copyBadge(fc) on both
// full sides (up to 20 MiB each) synchronously inside builder.fileHead BEFORE
// adding scanned/128 to b.ticks and BEFORE Step's more() yield check. One
// 19 MiB past-cap copy therefore blows a single Step(codeStep, 0) slice to
// ~9.7x codeStep (~316k ticks; ~19x on LF->CRLF flip), and on short-line CRLF
// files eolKind loops millions of times over bytes.IndexByte('\n'), blocking
// one UI frame slice for ~100 ms.
//
// Promise (R102): one build slice stays bounded near codeStep ticks and
// yields without blocking a frame on a 19-20 MiB past-cap copy.
func TestZZPO3Single20MiBCopyBlowsBuildSlice(t *testing.T) {
	const codeStep = 512 * 64 // ui.codeStep
	const targetBytes = 19 << 20

	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"

	makePair := func(line, eol string) (string, string) {
		unit := line + eol
		n := targetBytes / len(unit)
		oldS := strings.Repeat(unit, n)
		var nb strings.Builder
		nb.Grow(len(oldS) + 16)
		for i := range n {
			if i == n/2 {
				nb.WriteString("EDITED" + eol)
			} else {
				nb.WriteString(unit)
			}
		}
		return oldS, nb.String()
	}

	cases := []struct {
		name     string
		line     string
		eol      string
		maxSlice time.Duration
	}{
		{"lf_40B", "0123456789012345678901234567890123456789", "\n", 0},
		{"crlf_40B", "0123456789012345678901234567890123456789", "\r\n", 0},
		{"crlf_short_lines", "a", "\r\n", 40 * time.Millisecond},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			oldS, newS := makePair(tc.line, tc.eol)
			doc := buildReviewDocWithDeletes(t,
				map[string]string{"a_cap.go": capOld, "z_big.txt": oldS},
				map[string]string{"a_cap.go": capNew, "z_big.txt": newS},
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
				dt := time.Since(st)
				if dt > longest {
					longest = dt
				}
				if tk := src.Ticks(); tk > maxTicks {
					maxTicks = tk
				}
				if done {
					break
				}
			}
			if ownedCopyCount(src) != 0 {
				t.Fatalf("premise: build materialized %d copies", ownedCopyCount(src))
			}
			if maxTicks > 2*codeStep {
				t.Fatalf("R102 slice spike on 19 MiB %s past-cap copy: single Step took %d ticks (%v), budget is %d (%.1fx over)",
					tc.name, maxTicks, longest, codeStep, float64(maxTicks)/float64(codeStep))
			}
			if tc.maxSlice > 0 && longest > tc.maxSlice {
				t.Fatalf("R102 UI-frame stall on 19 MiB %s past-cap copy: single Step took %v (want <= %v; ticks=%d)",
					tc.name, longest, tc.maxSlice, maxTicks)
			}
		})
	}
}

// TestZZPO3SingleMarkPatchOn20MiBCopyAndFoldedFileRefused: ticking one item in
// a 2-item 19 MiB past-cap copy — or in a 2-item 19 MiB folded file (even
// inside MaxFiles=64, because foldedRow builds no fileTint) — calls fileHead ->
// badgeOf -> copyBadge on row 0, charging ~316k ticks (~9.7x PatchBudget) and
// causing row 1 to hit overBudget() and refuse the Patch ("more work than a
// frame's slice"), forcing a full rebuild for a single tick.
//
// Promise (R102): marking one item in a 2-item file (past-cap copy or folded
// file) patches in place within PatchBudget = codeStep.
func TestZZPO3SingleMarkPatchOn20MiBCopyAndFoldedFileRefused(t *testing.T) {
	const codeStep = 512 * 64 // ui.codeStep
	const targetBytes = 19 << 20

	unit := "0123456789012345678901234567890123456789\n"
	n := targetBytes / len(unit)
	oldS := strings.Repeat(unit, n)
	var nb strings.Builder
	nb.Grow(len(oldS) + 64)
	for i := range n {
		if i == 100 || i == n-100 {
			fmt.Fprintf(&nb, "EDITED_LINE_%07d_01234567890123456789\n", i)
		} else {
			nb.WriteString(unit)
		}
	}
	newS := nb.String()

	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"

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
	dBig, err := view.NewDocumentBytes([]byte(newS), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dBig.Close)

	t.Run("past_cap_copy", func(t *testing.T) {
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
		t.Cleanup(src.Close)
		src.PatchBudget = codeStep
		opts := tintOpts(tintTheme())
		opts.MaxFiles = 1
		src.Update(doc0, opts)

		if !src.Patch(doc1, opts, Change{Rows: rows, Tail: tail}) {
			t.Fatalf("single-item mark Patch refused on 2-item 19 MiB past-cap copy (%q; ticks=%d, PatchBudget=%d)",
				src.Refusal(), src.Ticks(), codeStep)
		}
	})

	t.Run("folded_file_inside_cap", func(t *testing.T) {
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_big.txt": dBig}})
		t.Cleanup(src.Close)
		src.PatchBudget = codeStep
		opts := tintOpts(tintTheme())
		opts.FoldFiles = map[string]bool{"z_big.txt": true}
		src.Update(doc0, opts)

		if !src.Patch(doc1, opts, Change{Rows: rows, Tail: tail}) {
			t.Fatalf("single-item mark Patch refused on 2-item 19 MiB folded file inside MaxFiles=64 (%q; ticks=%d, PatchBudget=%d)",
				src.Refusal(), src.Ticks(), codeStep)
		}
	})
}
