package mdstyle

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Reviewer (guard, not a finding): the incremental Doc against a Doc parsed
// from a fresh buffer holding the same text, after random multi-hunk edits at
// raw byte offsets (clipped only to rune and CRLF boundaries), with whole
// lines and fragments chosen to cross block boundaries: setext underlines,
// tables, fences inside quotes and lists, lazy lines, tasks, CRLF, lone '\r',
// multi-byte text, empty file, edits at EOF.
func TestZZRevMdproseIncrementalDifferential(t *testing.T) {
	lines := []string{
		"para text", "more text", "===", "---", "- item", "  - sub", "* star",
		"1. one", "2) two", "> quote", "> > deep", ">", "```", "```go", "~~~",
		"````", "    icode", "\ticode", "| a | b |", "|---|---|", "a | b", "--- | ---",
		"| 1 | 2 |", "# H1", "## H2", "###### H6", "#notheading", "***", "_ _ _",
		"", "", "   ", "é日本語 **bold**", "- [ ] task", "- [x] done", "  lazy",
		"\\| esc", "x\r", "> ```", "> - q item", "   > spaced",
	}
	frag := []string{"\n", "\r\n", "\n\n", "> ", "- ", "  ", "```", "===", "---", "|", "#", " ", "x", "é", "\t", "\r"}
	gen := func(rng *rand.Rand, n int) string {
		var sb strings.Builder
		for range n {
			sb.WriteString(lines[rng.Intn(len(lines))])
			if rng.Intn(6) == 0 {
				sb.WriteString("\r\n")
			} else {
				sb.WriteString("\n")
			}
		}
		return sb.String()
	}
	for seed := int64(1); seed <= 60; seed++ {
		rng := rand.New(rand.NewSource(seed))
		b := buffer.New(rope.FromString(gen(rng, rng.Intn(40))), buffer.Options{})
		var inc Doc
		inc.Update(b.Snapshot())
		for step := 0; step < 120; step++ {
			r := b.Snapshot().Text()
			n := r.Len()
			var eds []change.Replace
			hunks := 1 + rng.Intn(3)
			last := 0
			for h := 0; h < hunks && last <= n; h++ {
				a := r.ClipOffset(last+rng.Intn(n-last+1), rope.Left)
				if a < last {
					break
				}
				e := r.ClipOffset(a+rng.Intn(min(60, n-a)+1), rope.Right)
				var txt string
				switch rng.Intn(3) {
				case 0:
					txt = gen(rng, rng.Intn(3))
				case 1:
					for range rng.Intn(4) {
						txt += frag[rng.Intn(len(frag))]
					}
				}
				if a == e && txt == "" {
					continue
				}
				eds = append(eds, change.Replace{Start: a, End: e, Text: txt})
				last = e + 1
			}
			if len(eds) == 0 {
				continue
			}
			cs, err := change.New(n, eds...)
			if err != nil {
				continue
			}
			snap := b.Snapshot()
			if _, err := b.Apply(buffer.Tx{Actor: 1, Base: snap.Rev(), Changes: cs}); err != nil {
				continue
			}
			ns := b.Snapshot()
			inc.Update(ns)
			var full Doc
			full.Update(buffer.New(rope.FromString(ns.Text().String()), buffer.Options{}).Snapshot())
			assertDocsEqual(t, fmt.Sprintf("seed=%d step=%d text=%q", seed, step, ns.Text().String()), &inc, &full)
		}
	}
}
