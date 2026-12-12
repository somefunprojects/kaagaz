package view

import (
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// zzr3LongMedian is the median time of n runs of f.
func zzr3LongMedian(n int, f func()) time.Duration {
	ds := make([]time.Duration, n)
	for i := range ds {
		t0 := time.Now()
		f()
		ds[i] = time.Since(t0)
	}
	slices.Sort(ds)
	return ds[n/2]
}

func zzr3LongOpen(t testing.TB, text string, wrap bool) *harness {
	x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
	x.doc = NewDocument(text, buffer.Options{Now: func() time.Time { return x.now }})
	x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	x.ed.Wrap = wrap
	x.ed.Event(x.host, port.FocusEvent{Focused: true})
	x.frame()
	return x
}

// DECISIONS W11: "Keystroke plus frame, wrap off / on: ordinary line 0.070 /
// 0.061 ms; 10,000-character line 0.072 / 0.069 ms [...] Budget: 1 ms of an
// 8.3 ms frame", and Review 2 "Measured": "A keystroke on a long line [...]
// is far inside the 1 ms budget."
//
// With soft wrap on, a keystroke in a long line of CJK (or any text without
// ASCII) costs 5 to 8 ms, fifty times the same keystroke in English, and
// every page move as much. breakRows (wrap.go:286) asks IsStop for every
// place between two wide characters; IsStop -> clusterAround -> safeStart
// (textutil.go:23) walks back to two adjacent ASCII bytes, of which there
// are none, and segments the piece from its start: quadratic in the piece
// (2 to 3 KB), paid again for each piece the frame wraps.
func TestZZReview3LongWrappedCJKKeystrokeIsOverBudget(t *testing.T) {
	loadbudget.Watch(t)
	measure := func(text string) time.Duration {
		x := zzr3LongOpen(t, text, true)
		defer x.doc.Close()
		defer x.ed.Close()
		x.setSel(0, selection.Caret(x.ed.snapOff(len(text)/2, false)))
		x.ed.touched(x.host, 0)
		x.frame()
		return zzr3LongMedian(15, func() { x.doArgs("edit.insert", Args{Text: "k"}); x.frame() })
	}
	r := rand.New(rand.NewSource(5))
	// 10,000 characters each
	latin := measure(zzr3LongProse(r, 10000))
	cjk := measure(longTexts["CJK"](r, 30000))
	t.Logf("keystroke + frame in a wrapped line of 10,000 characters: English %v, CJK %v", latin, cjk)
	if cjk > loadbudget.Budget(3*time.Millisecond) && cjk > 10*latin {
		t.Errorf("a keystroke and a frame in a wrapped line of 10,000 CJK characters take %v (the same in English: %v); the budget is 1 ms", cjk, latin)
	}
}

// DECISIONS W11: "Keystroke plus frame [...] a million lines 0.074 / 0.070
// ms", item 9 "No whole-line reads" and patchLines' comment "lines after a
// change in the number of lines are renumbered, so nothing else is read
// from the rope again".
//
// Editor.lines (editor.go:269-277) keeps the text of every line that was
// ever looked at, for good, and renumber (state.go:341, 348-362) copies
// that whole map whenever an edit adds or removes a line. So Enter costs
// O(lines seen so far): after paging once through a 600,000-line file every
// Enter and every joining backspace takes 15 ms or more (100 ms after a
// million lines), and the cache is a second copy of the file.
func TestZZReview3LongEnterCostGrowsWithLinesSeen(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("wall-clock bound; runs in scripts/check full")
	}
	const lines = 600_000
	x := zzr3LongOpen(t, strings.Repeat("lorem ipsum dolor sit amet 0123456789\n", lines), false)
	enter := func() time.Duration {
		return zzr3LongMedian(9, func() {
			x.do("edit.newline")
			x.frame()
			x.do("delete.charLeft")
			x.frame()
		}) / 2
	}
	x.setSel(0, selection.Caret(x.ed.text.LineStart(lines/2)+5))
	x.ed.touched(x.host, 0)
	x.frame()
	before := enter()
	x.do("cursor.docStart")
	x.frame()
	for x.ed.sel.Main().Head < x.ed.text.Len()-40 { // page through the file, as a reader does
		x.do("cursor.pageDown")
		x.frame()
	}
	x.setSel(0, selection.Caret(x.ed.text.LineStart(lines/2)+5))
	x.ed.touched(x.host, 0)
	x.frame()
	after := enter()
	t.Logf("Enter + frame in a %d-line file: %v when opened, %v after paging through it (%d line texts kept)", lines, before, after, len(x.ed.lines))
	if after > loadbudget.Budget(5*time.Millisecond) && after > 20*before {
		t.Errorf("Enter and a frame take %v after the file's %d lines were paged through once, %v before; the budget is 1 ms", after, lines, before)
	}
}

func zzr3LongProse(r *rand.Rand, n int) string {
	var sb strings.Builder
	sb.Grow(n + 16)
	w := strings.Fields("the quick brown fox jumps over a lazy dog while seventeen improbable zeppelins drift past an unremarkable lighthouse, and nobody at all minds; it is Tuesday")
	for sb.Len() < n {
		sb.WriteString(w[r.Intn(len(w))])
		sb.WriteByte(' ')
	}
	return sb.String()
}

// DECISIONS, "Review 2" C: "plus one pass over the line's spans to renumber
// them: O(n / 2.5 KB) additions, the only term that grows with n. [...] 500
// MB of prose would be some 200,000 spans (estimated 0.2 to 0.5 ms a
// keystroke; not measured)", and "Measured": "A keystroke on a long line
// [...] is far inside the 1 ms budget."
//
// Measured here: 187,664 spans and about 2 ms a keystroke (2.5 ms near the
// line's start), four to ten times the estimate and over the budget. It is
// not "additions": spliceLong copies every span of the line into a new
// slice for each edit (lines.go:545, 556, 704: 80 bytes a span, 15 MB), and
// reindex (lines.go:381) reallocates three more arrays from the edit on.
// (This test builds a 500 MB line: about 1.5 GB for a few seconds.)
func TestZZReview3LongProse500MBKeystrokeIsOverBudget(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("builds a 500 MB line")
	}
	r := rand.New(rand.NewSource(1))
	text := zzr3LongProse(r, 500<<20)
	n := len(text)
	x := zzr3LongOpen(t, text, false)
	text = ""
	defer x.doc.Close()
	defer x.ed.Close()
	x.setSel(0, selection.Caret(n/2))
	x.ed.touched(x.host, 0)
	x.frame()
	key := zzr3LongMedian(15, func() { x.doArgs("edit.insert", Args{Text: "x"}); x.frame() })
	t.Logf("500 MB of prose in one line: %d spans, keystroke + frame %v", len(x.ed.long[0].sp), key)
	if key > loadbudget.Budget(time.Millisecond) {
		t.Errorf("a keystroke and a frame in the middle of 500 MB of prose take %v (%d spans); estimated 0.2 to 0.5 ms, budget 1 ms", key, len(x.ed.long[0].sp))
	}
}
