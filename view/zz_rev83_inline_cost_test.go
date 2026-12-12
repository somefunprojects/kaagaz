package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// The inline pass is superlinear in a paragraph piece's bytes: a piece is
// capped at 200 lines, not at a size, so up to ~800 KB of one paragraph is
// parsed at once. Unclosed "](", unclosed "<!--" and deep emphasis nesting
// each rescan the rest of the piece. Measured: 70 KB of "[a](b " costs
// ~0.7 s per keystroke, 720 KB over 100 s (the editor is frozen).
func TestZZRev83InlineCostIsLinear(t *testing.T) {
	loadbudget.Watch(t)
	for name, src := range map[string]string{
		"unclosed links":    strings.Repeat(strings.Repeat("[a](b ", 600)+"\n", 20),
		"unclosed comments": strings.Repeat(strings.Repeat("<!-- ", 700)+"\n", 40),
		"nested emphasis":   strings.Repeat(strings.Repeat("*a ", 600)+"\n", 10) + strings.Repeat(strings.Repeat(" a*", 600)+"\n", 10),
	} {
		x := mdHarness(t, src)
		x.goTo(len(src) / 2)
		x.frame()
		t0 := time.Now()
		x.typ("x")
		x.frame()
		if d := time.Since(t0); d > loadbudget.Budget(60*time.Millisecond) {
			t.Errorf("%s (%d KB, one paragraph): a keystroke and its frame took %v", name, len(src)>>10, d)
		}
	}
}
