package reviewcomp

import (
	"context"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// TestR81NRandomRawSpansDiffLines restates TestZZCRLF4RandomRawSpans (skipped
// by name: it promised git's line count) under ruling 3 (2026-12-07): the
// same generator and seeds (lone CR, "\r\r\n", "\r\r\r", a BOM), the same
// span, RowRange and RowOf checks; a block's lines are the diff's (bytetext:
// a lone CR ends a line), first the diff's line at the span's start and
// last == first+rows-1, one line per row, for every file.
func TestR81NRandomRawSpansDiffLines(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	for iter := 0; iter < 3000; iter++ {
		lines := crlf4Lines(rng, 1+rng.Intn(12))
		pre := ""
		if rng.Intn(3) == 0 {
			pre = string(bom)
		}
		base := pre + strings.Join(lines, "")
		var now []string
		for _, l := range lines {
			switch rng.Intn(4) {
			case 0: // removed
			case 1:
				now = append(now, "N"+l)
			default:
				now = append(now, l)
			}
		}
		nowText := pre + strings.Join(now, "")
		var ft fileTint
		if !ft.setBase([]byte(base)) {
			t.Fatalf("premise: base not text: %q", base)
		}
		snap := snapOf(t, nowText)
		r := diffFile(context.Background(), ft.base, ft.baseBOM, ft.baseCRs, snap, 0)
		if r == nil {
			continue
		}
		if len(r.blockSpans) != len(r.blocks) {
			t.Fatalf("base %q now %q: %d spans for %d blocks", base, nowText, len(r.blockSpans), len(r.blocks))
		}
		raw := []byte(base)
		bt := bytetext.New(raw)
		for i, b := range r.blocks {
			sp := r.blockSpans[i]
			if sp[0] < len(pre) || sp[0] > sp[1] || sp[1] > len(raw) {
				t.Fatalf("base %q now %q: block %d span %v out of the raw base (len %d)", base, nowText, i, sp, len(raw))
			}
			bb := BaseBlock{Text: raw, Start: sp[0], End: sp[1], Rows: b.Lines}
			s, e, first, last, ok := bb.RowRange(0, len(b.Lines)-1)
			if !ok || s != sp[0] || e != sp[1] {
				t.Fatalf("base %q now %q: block %d rows %q, span %v = %q: RowRange = %d..%d ok=%v",
					base, nowText, i, b.Lines, sp, raw[sp[0]:sp[1]], s, e, ok)
			}
			// the diff's line at the span's start: the last line starting at
			// or before it (the first line starts at 0, before a BOM)
			want := sort.Search(bt.Lines(), func(k int) bool { return bt.LineStart(k) > sp[0] }) - 1
			if bt.LineStart(want) != sp[0] && sp[0] != len(pre) {
				t.Fatalf("base %q: block %d span %v starts inside line %d", base, i, sp, want)
			}
			if first != want || last != want+len(b.Lines)-1 {
				t.Fatalf("base %q: block %d rows %q lines %d..%d, want the diff's %d..%d",
					base, i, b.Lines, first, last, want, want+len(b.Lines)-1)
			}
			if got, ok := bb.RowOf(sp[1] - 1); !ok || got != len(b.Lines)-1 {
				t.Fatalf("base %q: block %d RowOf(last byte) = %d %v, want %d", base, i, got, ok, len(b.Lines)-1)
			}
		}
	}
}
