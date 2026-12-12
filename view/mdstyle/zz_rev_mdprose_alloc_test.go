package mdstyle

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Reviewer: plan 19 §4.1 budgets a keystroke at <= 50 KB of allocations.
// In a 60-line paragraph (15 KB, under the 16 KB / 64-line unit caps) every
// Spans(i) call rebuilds the whole paragraph string in Doc.unit before it
// can even look the content-keyed cache up, so restyling one screen (40
// lines) after one typed byte allocates 40 x ~15 KB (plus builder growth).
// The cache saves inline() work, not the 15 KB key built per line.
func TestZZRevMdproseSpansAllocPerKeystroke(t *testing.T) {
	line := strings.Repeat("word ", 50) // 250 bytes, plain paragraph text
	var sb strings.Builder
	for range 60 {
		sb.WriteString(line)
		sb.WriteString("\n")
	}
	b := buffer.New(rope.FromString(sb.String()), buffer.Options{})
	var d Doc
	d.Update(b.Snapshot())
	for i := range 40 {
		d.Spans(i)
	}
	off := b.Snapshot().Text().LineStart(30) + 3
	applyTx(t, b, change.Replace{Start: off, End: off, Text: "x"})
	_, bytes := measureMem(func() {
		d.Update(b.Snapshot())
		for i := range 40 {
			d.Spans(i)
		}
	})
	t.Logf("one keystroke, 40 visible lines of a 60-line paragraph: %d KB", bytes>>10)
	if bytes > 256<<10 {
		t.Fatalf("restyling 40 lines after one keystroke allocated %d KB (plan budget 50 KB; limit here 256 KB): Doc.unit builds the whole paragraph per line", bytes>>10)
	}
}
