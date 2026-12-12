package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Round 2, cost: after a keystroke every live excerpt's marks are made
// again for the new snapshot. Measured here as the whole of it, every
// excerpt of a 5,000-function file with 500 changed blocks asked for its
// window and marks (a frame asks only those on screen).
func TestTFWSMarkCostPerKeystroke(t *testing.T) {
	var b, c strings.Builder
	b.WriteString("package main\n\n")
	c.WriteString("package main\n\n")
	for i := range 5000 {
		f := "func F" + strings.Repeat("x", i%5) + string(rune('a'+i%26)) + "() {\n\ta := 1 // é\n\tb := 2\n\treturn\n}\n\n"
		b.WriteString(f)
		if i%10 == 0 { // an indent change beside a real change
			f = strings.Replace(strings.Replace(f, "\ta := 1", "    a := 1  ", 1), "b := 2", "b := 3", 1)
		}
		c.WriteString(f)
	}
	r := newR77(t, func(r *r77Rig) { r.write("main.go", b.String()) })
	tfwsWrite(r, c.String())
	tfwsAt(r, "\treturn")
	r.s.typ("x")
	snap := r.w.ReviewComposite()
	var items []view.Item
	for i := range snap.Len() {
		if x := snap.Item(i); x.Text != nil && x.Text.Window != nil {
			items = append(items, x)
		}
	}
	if len(items) < 400 {
		t.Fatalf("premise: %d live excerpts", len(items))
	}
	pass := func() time.Duration {
		start := time.Now()
		for _, x := range items {
			buf := x.Text.Doc.Buf.Snapshot()
			if w, ok := x.Text.Window(buf); ok {
				x.Text.Decor(buf, buf.Text().LineStart(w.First), buf.Text().LineEnd(w.Last))
			}
		}
		return time.Since(start)
	}
	var cold, warm time.Duration
	for range 5 {
		r.s.press(port.KeyBackspace, 0) // a new snapshot: every memo is old
		r.s.typ("x")
		c, w := pass(), pass() // the second finds the marks made
		cold, warm = max(cold, c), max(warm, w)
	}
	t.Logf("window and decor of all %d excerpts after a keystroke: worst %v with the marks made, %v with them kept: marks ≈ %.1f µs per excerpt",
		len(items), cold, warm, float64((cold-warm).Microseconds())/float64(len(items)))
}
