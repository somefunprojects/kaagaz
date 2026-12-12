package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// Reviewer (rev-h12): the cut line of a folder's walk (ListShort) is said
// in quick open at a narrow width too, where the "N more" line and the cut
// share one row. The promise: the cut is said in one line; a list that is
// not the whole folder must not look whole.
func TestQuickOpenZZRevH12CutSaidWhenNarrow(t *testing.T) {
	why := "only the first 50000 files are listed and searched (file cap)"
	var many []string
	for i := range 300 {
		many = append(many, fmt.Sprintf("gen/f%03d.md", i))
	}
	for _, width := range []float32{1100, 480, 320} {
		w, s := newFind(t, map[string]string{"a.go": "x\n"})
		w.SetPaths(func(context.Context, bool) ([]string, error) { return many, &ListShort{Why: why} })
		s.size.X = width
		s.quickOpen()
		s.typ("gen")
		s.frame()
		if got := strings.Join(s.c.texts, "|"); !strings.Contains(got, "only the first") {
			t.Errorf("width %v: the cut is not painted: %q", width, got)
		}
	}
}
