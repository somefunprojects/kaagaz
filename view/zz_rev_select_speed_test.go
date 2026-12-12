package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review (keys-select): DECISIONS says 5 243 matches in 10 MB take ~9 ms;
// that holds only for ASCII neighbours (asciiStop). The same count in
// Japanese text goes through snapOff's per-line path for every match:
// ~130 ms, a visible stall on one key. Same 50 ms bar as
// TestSelectAllOccurrencesBig.
func TestRevSelectAllOccurrencesNonASCIIBig(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("10 MB")
	}
	var b strings.Builder
	for b.Len() < 10<<20 {
		if b.Len()%2000 < 30 {
			b.WriteString("日本 ")
		}
		b.WriteString("ヘイスタック わら\n")
	}
	text := b.String()
	n := strings.Count(text, "日本")
	x := newHarness(t, text)
	at := strings.Index(text, "日本") + 3
	best := time.Hour
	for range 3 {
		x.setSel(0, selection.Caret(at))
		t0 := time.Now()
		x.do("select.allOccurrences")
		best = min(best, time.Since(t0))
	}
	if got := len(x.ed.Selections().Ranges()); got != n {
		t.Fatalf("%d selections, want %d", got, n)
	}
	if best > loadbudget.Budget(50*time.Millisecond) {
		t.Fatalf("select all occurrences of %d non-ASCII matches in %d MB took %v", n, len(text)>>20, best)
	}
}

// Review (keys-select): a minified file (one 5 MB line of JSON). Every
// expand reads the whole line (wordRun's e.line), ~20-35 ms even for the
// first step, and the line-to-file press ~230 ms. DECISIONS' bar is the
// 10 MB short-line case (~45 ms); a press here should stay under it too.
func TestRevExpandOneLongLine(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("5 MB")
	}
	var b strings.Builder
	b.WriteString("{")
	for b.Len() < 5<<20 {
		b.WriteString(`"k":[1,2,{"a":"b"}],`)
	}
	b.WriteString("}\n")
	text := b.String()
	x := newHarness(t, text)
	at := len(text) / 2
	at = strings.Index(text[at:], `"a"`) + at + 1
	x.setSel(0, selection.Caret(at))
	for i := range 8 {
		t0 := time.Now()
		if x.doArgs("select.expand", Args{}) != Done {
			break
		}
		if d := time.Since(t0); d > loadbudget.Budget(50*time.Millisecond) {
			r := x.ed.Selections().Main()
			t.Fatalf("expand press %d (to %d bytes) took %v in a 5 MB line", i+1, r.To()-r.From(), d)
		}
	}
}
