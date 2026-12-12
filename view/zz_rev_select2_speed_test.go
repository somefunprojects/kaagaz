package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// revExpandTimed presses expand up to n times from sel and fails on any
// press over 41 ms.
func revExpandTimed(t *testing.T, name, text string, n int, rs ...selection.Range) {
	t.Helper()
	x := newHarness(t, text)
	x.setSel(0, rs...)
	for i := range n {
		t0 := time.Now()
		res := x.doArgs("select.expand", Args{})
		d := time.Since(t0)
		r := x.ed.Selections().Main()
		if d > loadbudget.Budget(41*time.Millisecond) {
			t.Errorf("%s: expand press %d (now %d bytes) took %v (> 41 ms)", name, i+1, r.To()-r.From(), d)
			return
		}
		if res != Done {
			return
		}
	}
}

// Review (select2): two 5 MB lines, a cursor at the end of each (the marks
// hold one line).
func TestRevSelect2ExpandTwo5MBLines(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("10 MB")
	}
	var b strings.Builder
	b.WriteString("{")
	for b.Len() < 5<<20 {
		b.WriteString(`"k":[1,2,{"a":"b"}],`)
	}
	b.WriteString("}")
	line := b.String()
	text := line + "\n" + line + "\n"
	a1 := strings.LastIndex(line, `"a"`) + 1
	a2 := len(line) + 1 + a1
	revExpandTimed(t, "two lines", text, 8, selection.Caret(a1), selection.Caret(a2))
}
