package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// zzr4TabWidth is the advance of the tab at byte col of line 1, by the
// caret x on either side of it.
func zzr4TabWidth(t *testing.T, x *harness, col int) float64 {
	t.Helper()
	e := x.ed
	ls := e.text.LineStart(1)
	if e.text.Slice(ls+col, ls+col+1).String() != "\t" {
		t.Fatalf("no tab at column %d", col)
	}
	x.setSel(0, selection.Caret(ls+col))
	x.frame()
	_, r0, x0 := e.caretPos(ls + col)
	_, r1, x1 := e.caretPos(ls + col + 1)
	if r0 != r1 {
		t.Fatalf("the tab is at a row end")
	}
	return x1 - x0
}

// Promise (DECISIONS "Review 3: wrap" A: "A tab in a line with
// right-to-left script is one blank wide, wrapped or not; it is not a tab
// stop. The pieces of a line past longLineBytes go through the same two
// rules"). Repro: a line with a Hebrew word at its start and a tab 10 KB
// further in: as a short line (Hebrew + tab) the tab is one blank; in the
// long line the piece holding the tab has no Hebrew, so its tab goes to a
// tab stop (hasRTL is asked of the piece's text, layout.go:360). The width
// of a tab depends on how long the line is.
func TestZZReview4LongRTLLineTabIsABlank(t *testing.T) {
	short := "שלום abc\tdef"
	xs := newHarness(t, "head\n"+short+"\ntail\n")
	ws := zzr4TabWidth(t, xs, strings.Index(short, "\t"))

	long := "שלום " + strings.Repeat("word ", 2000) + "abc\tdef " + strings.Repeat("word ", 200)
	xl := newHarness(t, "head\n"+long+"\ntail\n")
	wl := zzr4TabWidth(t, xl, strings.Index(long, "\t"))
	t.Logf("tab after Hebrew: short line %.1f px, long line %.1f px (a blank is %d px)", ws, wl, testCW)
	if ws != wl {
		t.Errorf("the same tab in a line with Hebrew is %.1f px wide in a short line and %.1f px in a long one", ws, wl)
	}
}

// Promise (DECISIONS "Review 3: wrap" B, limits: "A line of up to 16 KB,
// and any line read from its top, has none [no short row]"; the seam stays
// "until the width or its text changes"). Repro: a wrapped 60 KB line of
// prose; cmd-End (a jump past 16 KB), then cmd-Home and page down through
// the whole line: the line HAS now been read from its top, and still wraps
// unlike the same text as a short line (the seam's short row is kept).
func TestZZReview4SeamShortRowStaysAfterReadingFromTheTop(t *testing.T) {
	var sb strings.Builder
	words := []string{"the ", "quick ", "brown ", "fox ", "jumps ", "over ", "a ", "lazy ", "dog, ", "and "}
	for i := 0; sb.Len() < 60000; i++ {
		sb.WriteString(words[(i*7+i/3)%len(words)])
	}
	long := sb.String()
	x := newWrapHarness(t, "head\n"+long+"\ntail\n", 620, 400)
	e := x.ed
	x.do("cursor.docEnd")
	x.frame()
	x.do("cursor.docStart")
	x.frame()
	for i := 0; i < 400; i++ {
		x.do("cursor.pageDown")
		x.frame()
	}
	got, _ := viewStarts(t, e, 1)
	want := wholeLineStarts(x, long)
	if d := firstDiff(got, want); d >= 0 {
		t.Errorf("after a jump to the end and reading the line from its top, row %d of %d differs from the line wrapped whole (%d rows, whole: %d)", d, len(got), len(got), len(want))
	}
}

// Promise (budget: 1 ms per keystroke + frame; R17 "one huge cluster is
// one piece however long"; DECISIONS declares "a megabyte-sized one is
// unusable"). Measured with the fake shaper: typing right after a cluster
// of 40 KB / 160 KB costs 5.4 / 7.4 ms; right+left across it 3.7 / 14 ms,
// growing with the cluster. Repro: line "a" + N combining acute accents,
// N = 5,000 / 20,000 / 80,000; type "k" at its end; arrow right and left.
func TestZZReview4HugeClusterInViewCostsEveryKeystroke(t *testing.T) {
	loadbudget.Watch(t)
	for _, n := range []int{5000, 20000, 80000} {
		x := newHarness(t, "above\na"+strings.Repeat("́", n)+"\nbelow\n")
		x.setSel(0, selection.Caret(5))
		x.frame()
		d := zzr3LongMedian(9, func() { x.typ("k"); x.frame() })
		end := x.ed.text.LineEnd(1)
		x.setSel(0, selection.Caret(end))
		x.frame()
		d2 := zzr3LongMedian(9, func() { x.typ("k"); x.frame() })
		x.setSel(0, selection.Caret(x.ed.text.LineStart(1)))
		x.frame()
		d3 := zzr3LongMedian(9, func() { x.do("cursor.charRight"); x.do("cursor.charLeft"); x.frame() })
		t.Logf("one cluster of %d bytes in view: keystroke on another line + frame %v; typing after the cluster %v; right+left over it %v", 1+2*n, d, d2, d3)
		d = max(d, d2, d3)
		if d > loadbudget.Budget(5*time.Millisecond) {
			t.Errorf("with a cluster of %d bytes in view, a keystroke or arrow next to it and a frame take %v (budget 1 ms)", 1+2*n, d)
		}
	}
}
