package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review (keys-select): expand near the end of a 5 MB single line copies the
// entire 5 MB line multiple times per press (regionAround, lexRange, linesIn)
// and lexes all 5 MB twice, exceeding the 41 ms budget.
func TestNeonExpandEndOf5MBLine(t *testing.T) {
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
	at := strings.LastIndex(text, `"a"`) + 1
	x.setSel(0, selection.Caret(at))
	for i := range 8 {
		t0 := time.Now()
		if x.doArgs("select.expand", Args{}) != Done {
			break
		}
		if d := time.Since(t0); d > loadbudget.Budget(41*time.Millisecond) {
			r := x.ed.Selections().Main()
			t.Fatalf("expand press %d (to %d bytes) at end of 5 MB line took %v (> 41ms)", i+1, r.To()-r.From(), d)
		}
	}
}
