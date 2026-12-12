package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// Promise 9: typing never lags on a 10 MB file. The builder measured
// "needle", "e" and "a" (worst 18.5 ms, accepted). A query whose first
// letter is s or k (case partners outside ASCII: ſ, the Kelvin sign), or
// is not ASCII, leaves the fast byte scan and tries every byte rune by
// rune: about twice the accepted worst per key, for queries as common as
// "struct", "self" or "key". Each must cost no more than the fast path's
// worst ("a", the most matches) plus a margin; best of three runs.
func TestZZRevFindPerfSlowPathQueries(t *testing.T) {
	loadbudget.Watch(t)
	line := "a quick fox, a lazy dog and a needle sit by it. café straße\n"
	var b strings.Builder
	for range 10 << 20 / len(line) {
		b.WriteString(line)
	}
	w, s := newFind(t, map[string]string{"a.go": b.String()})
	s.chord('f', 0)
	cost := func(q string) time.Duration {
		best := time.Hour
		for range 3 {
			w.inp.ed.SelectRange(s.h, 0, len(w.inp.ed.Text()))
			s.typ("Z") // another query between: each run scans
			w.FindCount()
			w.inp.ed.SelectRange(s.h, 0, len(w.inp.ed.Text()))
			t0 := time.Now()
			s.typ(q)
			w.FindCount() // the matches brought up to date: what the key costs before the next frame can paint
			best = min(best, time.Since(t0))
		}
		t.Logf("%q: %d matches, %v", q, len(w.inp.find.ms), best)
		return best
	}
	fast := cost("a")
	for _, q := range []string{"s", "k", "é"} {
		if d := cost(q); d > fast*13/10+loadbudget.Budget(2*time.Millisecond) {
			t.Errorf("%q: a key took %v; \"a\" (1.2M matches, the fast path) took %v", q, d, fast)
		}
	}
}
