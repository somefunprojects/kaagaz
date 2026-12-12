package mdstyle

import (
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

func assertDocsEqual(t *testing.T, context string, inc, full *Doc) {
	t.Helper()
	if inc.Lines() != full.Lines() {
		t.Fatalf("%s: line count inc=%d full=%d", context, inc.Lines(), full.Lines())
	}
	for i := range full.Lines() {
		il, fl := inc.Line(i), full.Line(i)
		if il != fl {
			t.Fatalf("%s: line %d block mismatch:\n  inc : %+v\n  full: %+v", context, i, il, fl)
		}
		is, ih := inc.Spans(i)
		fs, fh := full.Spans(i)
		if ih != fh || len(is) != len(fs) {
			t.Fatalf("%s: line %d spans mismatch:\n  inc : hang=%d %+v\n  full: hang=%d %+v", context, i, ih, is, fh, fs)
		}
		for k := range is {
			if is[k] != fs[k] {
				t.Fatalf("%s: line %d span[%d] mismatch: inc=%+v full=%+v", context, i, k, is[k], fs[k])
			}
		}
	}
}

func applyTx(t *testing.T, b *buffer.Buffer, eds ...change.Replace) *buffer.Snapshot {
	t.Helper()
	snap := b.Snapshot()
	cs, err := change.New(snap.Text().Len(), eds...)
	if err != nil {
		t.Fatalf("change.New: %v", err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: 1, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return b.Snapshot()
}

func TestMdIncrementalEqualsFull(t *testing.T) {
	loadbudget.Watch(t)
	t.Run("TargetedEdgeCases", func(t *testing.T) {
		src := strings.Join([]string{
			"Title line 1",
			"Title line 2",
			"===",
			"",
			"col1 | col2",
			"--- | ---",
			"v1 | **v2**",
			"",
			"> quoted",
			"> - nested *list*",
			"  lazy cont",
			"",
			"```go",
			"code line",
			"```",
			"tail",
		}, "\n") + "\n"
		b := buffer.New(rope.FromString(src), buffer.Options{})
		var inc Doc
		inc.Update(b.Snapshot())

		check := func(label string) {
			t.Helper()
			snap := b.Snapshot()
			inc.Update(snap)
			var full Doc
			full.Update(snap)
			assertDocsEqual(t, label, &inc, &full)
		}

		// 1. Delete setext underline === -> lines 0,1 revert from Heading to Para.
		s := b.Snapshot().Text()
		applyTx(t, b, change.Replace{Start: s.LineStart(2), End: s.LineEnd(2), Text: ""})
		check("delete ===")

		// 2. Restore --- setext underline -> lines 0,1 become H2.
		s = b.Snapshot().Text()
		applyTx(t, b, change.Replace{Start: s.LineStart(2), End: s.LineEnd(2), Text: "---"})
		check("restore ---")

		// 3. Split setext heading with blank line on line 1.
		s = b.Snapshot().Text()
		applyTx(t, b, change.Replace{Start: s.LineStart(1), End: s.LineEnd(1), Text: ""})
		check("split setext")

		// 4. Delete table delimiter row -> THead reverts to Para.
		s = b.Snapshot().Text()
		applyTx(t, b, change.Replace{Start: s.LineStart(5), End: s.LineEnd(5), Text: "plain"})
		check("break table delim")

		// 5. Restore table delimiter and edit header pipe count in multi-hunk edit.
		s = b.Snapshot().Text()
		applyTx(t, b,
			change.Replace{Start: s.LineEnd(4), End: s.LineEnd(4), Text: " | col3"},
			change.Replace{Start: s.LineStart(5), End: s.LineEnd(5), Text: "---|---|---"},
		)
		check("multi-hunk table restore 3 cols")

		// 6. Open unclosed fence at top, then close it.
		applyTx(t, b, change.Replace{Start: 0, End: 0, Text: "```\n"})
		check("open top fence")
		s = b.Snapshot().Text()
		applyTx(t, b, change.Replace{Start: 0, End: s.LineStart(1), Text: ""})
		check("remove top fence")

		// 7. CRLF edits.
		crlf := "head\r\n===\r\na | b\r\n---|---\r\n1 | 2\r\n"
		cb := buffer.New(rope.FromString(crlf), buffer.Options{})
		var cinc Doc
		cinc.Update(cb.Snapshot())
		cs := cb.Snapshot().Text()
		applyTx(t, cb, change.Replace{Start: cs.LineStart(1), End: cs.LineStart(2), Text: ""})
		var cfull Doc
		cinc.Update(cb.Snapshot())
		cfull.Update(cb.Snapshot())
		assertDocsEqual(t, "crlf delete ===", &cinc, &cfull)
	})

	t.Run("SeededRandomEdits", func(t *testing.T) {
		tokens := []string{
			"===", "---", "|", " | ", "---|---|---", "---|---", "```", "~~~",
			"> ", "- ", "  - ", "1. ", "# ", "## ", "### ", "**bold**", "*em*",
			"`code`", "~~del~~", "[link](url)", "word", " ", "\n", "\r\n", "\n\n",
			"    indented", "- [ ] task", "- [x] done",
		}
		seeds := 15
		steps := 150
		for seed := int64(1); seed <= int64(seeds); seed++ {
			rng := rand.New(rand.NewSource(seed * 7919))
			var sb strings.Builder
			for range 25 {
				sb.WriteString(tokens[rng.Intn(len(tokens))])
				sb.WriteString(tokens[rng.Intn(len(tokens))])
				if rng.Intn(5) == 0 {
					sb.WriteString("\r\n")
				} else {
					sb.WriteString("\n")
				}
			}
			b := buffer.New(rope.FromString(sb.String()), buffer.Options{})
			var inc Doc
			inc.Update(b.Snapshot())

			for step := range steps {
				snap := b.Snapshot()
				r := snap.Text()
				n := r.Len()
				hunks := 1
				if rng.Intn(4) == 0 && n > 12 {
					hunks = 2 + rng.Intn(3)
				}
				// Pick sorted disjoint byte intervals.
				pts := make([]int, hunks*2)
				for k := range pts {
					p := rng.Intn(n + 1)
					pts[k] = r.ClipOffset(p, rope.Left)
				}
				// Simple insertion sort of pts.
				for i := 1; i < len(pts); i++ {
					for j := i; j > 0 && pts[j] < pts[j-1]; j-- {
						pts[j], pts[j-1] = pts[j-1], pts[j]
					}
				}
				var eds []change.Replace
				lastEnd := -1
				for h := 0; h < hunks; h++ {
					a, e := pts[2*h], pts[2*h+1]
					if a < lastEnd {
						continue
					}
					if a == lastEnd && a == e {
						continue
					}
					if e-a > 40 {
						e = r.ClipOffset(a+40, rope.Left)
					}
					var txt strings.Builder
					for range rng.Intn(3) {
						txt.WriteString(tokens[rng.Intn(len(tokens))])
					}
					eds = append(eds, change.Replace{Start: a, End: e, Text: txt.String()})
					lastEnd = e
				}
				if len(eds) == 0 {
					continue
				}
				applyTx(t, b, eds...)
				ns := b.Snapshot()
				inc.Update(ns)
				var full Doc
				full.Update(ns)
				assertDocsEqual(t, fmt.Sprintf("seed=%d step=%d", seed, step), &inc, &full)
			}
		}
	})

	t.Run("50kLineLocalityAndGapBuffer", func(t *testing.T) {
		var sb strings.Builder
		for i := range 10000 {
			fmt.Fprintf(&sb, "## Heading %d\n\nParagraph line one with **bold** and `code`.\nParagraph line two with *italic*.\n\n", i)
		}
		// 50,001 lines total.
		b := buffer.New(rope.FromString(sb.String()), buffer.Options{})
		if b.Snapshot().Text().LineCount() < 50000 {
			t.Fatalf("expected >=50k lines, got %d", b.Snapshot().Text().LineCount())
		}
		var inc Doc
		inc.Update(b.Snapshot())

		// Local paragraph edit around line 25,000 must rescan <= 20 lines.
		r := b.Snapshot().Text()
		target := 25002
		off := r.LineStart(target) + 5
		applyTx(t, b, change.Replace{Start: off, End: off, Text: "edited "})
		inc.Update(b.Snapshot())
		if got := inc.LastRescanned(); got > 20 {
			t.Fatalf("local edit in 50k-line doc rescanned %d lines, want <= 20", got)
		}

		// Insert newline in middle paragraph: also <= 20 lines.
		r = b.Snapshot().Text()
		off = r.LineStart(target) + 5
		applyTx(t, b, change.Replace{Start: off, End: off, Text: "\nnew para line"})
		inc.Update(b.Snapshot())
		if got := inc.LastRescanned(); got > 20 {
			t.Fatalf("local newline in 50k-line doc rescanned %d lines, want <= 20", got)
		}

		// Verify spot-check matches full parse.
		var full Doc
		full.Update(b.Snapshot())
		for _, ln := range []int{0, 1, target - 2, target - 1, target, target + 1, target + 2, full.Lines() - 1} {
			if inc.Line(ln) != full.Line(ln) {
				t.Fatalf("line %d mismatch: inc=%+v full=%+v", ln, inc.Line(ln), full.Line(ln))
			}
		}

		// Gap buffer check: 100 consecutive newlines at line 0 must be fast (O(1) amortized).
		t0 := time.Now()
		for range 100 {
			applyTx(t, b, change.Replace{Start: 0, End: 0, Text: "line\n"})
			inc.Update(b.Snapshot())
		}
		if el := time.Since(t0); el > loadbudget.Budget(50*time.Millisecond) {
			t.Fatalf("100 top-of-file newlines in 50k-line doc took %v (want < 50ms)", el)
		}

		// Monotonic split-tab / older snapshot ping-pong check.
		snapOld := b.Snapshot()
		applyTx(t, b, change.Replace{Start: 0, End: 0, Text: "# New Top\n"})
		snapNew := b.Snapshot()
		inc.Update(snapNew)
		// First switch to snapOld builds secondary slot; subsequent alternations rescan 0 lines.
		inc.Update(snapOld)
		for range 20 {
			inc.Update(snapNew)
			if got := inc.LastRescanned(); got != 0 {
				t.Fatalf("alternating back to snapNew rescanned %d lines, want 0", got)
			}
			inc.Update(snapOld)
			if got := inc.LastRescanned(); got != 0 {
				t.Fatalf("alternating back to snapOld rescanned %d lines, want 0", got)
			}
		}
	})

	t.Run("InlineCacheBoundedAndContentKeyed", func(t *testing.T) {
		var sb strings.Builder
		for i := range 2000 {
			fmt.Fprintf(&sb, "Paragraph %04d with **bold** and *italic* and `code` and [link](https://example.com/%d).\n\n", i, i)
		}
		b := buffer.New(rope.FromString(sb.String()), buffer.Options{})
		var d Doc
		d.Update(b.Snapshot())
		for i := 0; i < d.Lines(); i += 2 {
			d.Spans(i)
			if used := d.InlineCacheBytes(); used > maxInlineCacheBytes {
				t.Fatalf("inline cache exceeded 512 KB cap: %d bytes", used)
			}
		}
		// Content-keyed: editing line 0 keeps line 200's inline parse cached across rev change.
		before := d.InlineCacheBytes()
		if before == 0 {
			t.Fatal("expected non-empty inline cache")
		}
		applyTx(t, b, change.Replace{Start: 0, End: 0, Text: "X"})
		d.Update(b.Snapshot())
		if d.InlineCacheBytes() != before {
			t.Fatalf("inline cache was wiped on rev change: before=%d after=%d", before, d.InlineCacheBytes())
		}
	})

	t.Run("NoWholeFileOrLineStringCalls", func(t *testing.T) {
		for _, name := range []string{"doc.go", "block.go", "inline.go"} {
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for lineNo, line := range strings.Split(string(src), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "//") {
					continue
				}
				if strings.Contains(trimmed, ".String()") && (strings.Contains(trimmed, "t.String()") || strings.Contains(trimmed, ".Line(")) {
					t.Errorf("%s:%d contains forbidden rope flattening call: %s", name, lineNo+1, trimmed)
				}
			}
		}
	})
}

func measureMem(fn func()) (time.Duration, uint64) {
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	t0 := time.Now()
	fn()
	el := time.Since(t0)
	runtime.ReadMemStats(&m1)
	return el, m1.TotalAlloc - m0.TotalAlloc
}

func TestMdAdversarialLinearity(t *testing.T) {
	loadbudget.Watch(t)
	const (
		maxDur   = 5 * time.Millisecond // Promise 2: < 5 ms
		maxBytes = 4 << 20              // Promise 2: < 4 MB allocs
	)

	t.Run("DirectInlineEmphasisQuadraticBug", func(t *testing.T) {
		s := strings.Repeat("*", 10000) + strings.Repeat("[a](b)", 5000)
		st := make([]Style, len(s))
		fc := make([]Face, len(s))
		el, allocs := measureMem(func() {
			inline(s, st, fc)
		})
		t.Logf("direct inline emphasis: %v, %d KB", el, allocs>>10)
		if el > loadbudget.Budget(maxDur) || allocs > maxBytes {
			t.Fatalf("emphasis adversarial input too slow/heavy: %v, %d bytes", el, allocs)
		}
	})

	t.Run("DirectInlineLinkEndQuadraticBug", func(t *testing.T) {
		for _, suffix := range []string{"", ")"} {
			s := strings.Repeat("[", 5000) + strings.Repeat("]((", 5000) + suffix
			st := make([]Style, len(s))
			fc := make([]Face, len(s))
			el, allocs := measureMem(func() {
				inline(s, st, fc)
			})
			t.Logf("direct inline linkEnd (suffix=%q): %v, %d KB", suffix, el, allocs>>10)
			if el > loadbudget.Budget(maxDur) || allocs > maxBytes {
				t.Fatalf("linkEnd adversarial input too slow/heavy: %v, %d bytes", el, allocs)
			}
		}
		// Verify a valid nested link after unmatched '(' still parses accurately.
		valid := "[a](([b](c)"
		st, fc := make([]Style, len(valid)), make([]Face, len(valid))
		inline(valid, st, fc)
		if st[6] != Link {
			t.Fatalf("valid inner link [b](c) was missed: st=%v", st)
		}
	})

	t.Run("DocEmphasisAndLinkEnd", func(t *testing.T) {
		for name, src := range map[string]string{
			"emphasis": strings.Repeat("*", 10000) + strings.Repeat("[a](b)", 5000),
			"linkEnd":  strings.Repeat("[", 5000) + strings.Repeat("]((", 5000),
		} {
			b := buffer.New(rope.FromString(src), buffer.Options{})
			var d Doc
			el, allocs := measureMem(func() {
				d.Update(b.Snapshot())
				d.Spans(0)
			})
			t.Logf("Doc %s: %v, %d KB", name, el, allocs>>10)
			if el > loadbudget.Budget(maxDur) || allocs > maxBytes {
				t.Fatalf("Doc %s too slow/heavy: %v, %d bytes", name, el, allocs)
			}
		}
	})

	t.Run("10kLineSingleParagraphEditedAt5000", func(t *testing.T) {
		src := strings.Repeat("word **bold** and *italic* text\n", 10000)
		b := buffer.New(rope.FromString(src), buffer.Options{})
		var d Doc
		d.Update(b.Snapshot())

		off := b.Snapshot().Text().LineStart(5000) + 4
		applyTx(t, b, change.Replace{Start: off, End: off, Text: "x"})
		el, allocs := measureMem(func() {
			d.Update(b.Snapshot())
			sp, _ := d.Spans(5000)
			if len(sp) == 0 {
				t.Fatal("expected spans on line 5000")
			}
		})
		t.Logf("10k-line single para edit@5000: %v, %d KB, rescanned=%d", el, allocs>>10, d.LastRescanned())
		if el > loadbudget.Budget(maxDur) || allocs > maxBytes {
			t.Fatalf("10k-line para edit too slow/heavy: %v, %d bytes", el, allocs)
		}
		if d.LastRescanned() > 20 {
			t.Fatalf("10k-line para edit rescanned %d lines, want <= 20", d.LastRescanned())
		}
	})

	t.Run("1MBLineWith50kPipes", func(t *testing.T) {
		src := strings.Repeat("aaaaaaaaaaaaaaaaaaaa|", 50000) + "\n"
		b := buffer.New(rope.FromString(src), buffer.Options{})
		var d Doc
		el, allocs := measureMem(func() {
			d.Update(b.Snapshot())
			sp, _ := d.Spans(0)
			if len(sp) == 0 {
				t.Fatal("expected block span on 1 MB line")
			}
		})
		t.Logf("1 MB line 50k pipes: %v, %d KB", el, allocs>>10)
		if el > loadbudget.Budget(maxDur) || allocs > maxBytes {
			t.Fatalf("1 MB pipe line too slow/heavy: %v, %d bytes", el, allocs)
		}
	})

	t.Run("500ColBy200RowTable", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString("|" + strings.Repeat(" h |", 500) + "\n")
		sb.WriteString("|" + strings.Repeat("---|", 500) + "\n")
		row := "|" + strings.Repeat(" a |", 500) + "\n"
		for range 200 {
			sb.WriteString(row)
		}
		b := buffer.New(rope.FromString(sb.String()), buffer.Options{})
		var d Doc
		el, allocs := measureMem(func() {
			d.Update(b.Snapshot())
			// Style a full screenful (40 rows) of the 500-col table.
			for i := range 40 {
				d.Spans(i)
			}
		})
		t.Logf("500-col x 200-row table (update + 40 visible rows): %v, %d KB", el, allocs>>10)
		if el > loadbudget.Budget(maxDur) || allocs > maxBytes {
			t.Fatalf("500x200 table too slow/heavy: %v, %d bytes", el, allocs)
		}
	})
}
