package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// h12: a list cut by a folder's walk cap (ListShort) is listed, and its
// last line says why; with more rows than fit, both are said.
func TestQuickOpenH12ListShort(t *testing.T) {
	why := "only the first 2 files are listed and searched (file cap)"
	said := "only the first 2 files" // the painted line is cut to the pane
	w, s := newFind(t, map[string]string{"a.go": "x\n"})
	w.SetPaths(func(context.Context, bool) ([]string, error) {
		return []string{"a.go", "b.md"}, &ListShort{Why: why}
	})
	s.quickOpen()
	if got := strings.Join(s.c.texts, "|"); !slices.Equal(rows(w), []string{"a.go", "b.md"}) || !strings.Contains(got, said) {
		t.Fatalf("rows %v, painted %q", rows(w), got)
	}
	s.typ("zzz")
	s.frame()
	if got := strings.Join(s.c.texts, "|"); len(rows(w)) != 0 || !strings.Contains(got, why+" · no fi") { // the cut leads; the pane cuts the end
		t.Fatalf("no match: rows %v, painted %q", rows(w), got)
	}
	s.press(port.KeyEscape, 0)

	var many []string
	for i := range 300 {
		many = append(many, fmt.Sprintf("gen/f%03d.md", i))
	}
	w2, s2 := newFind(t, map[string]string{"a.go": "x\n"})
	w2.SetPaths(func(context.Context, bool) ([]string, error) { return many, &ListShort{Why: why} })
	s2.quickOpen()
	s2.typ("gen")
	s2.frame()
	if got := strings.Join(s2.c.texts, "|"); len(rows(w2)) != 200 || !strings.Contains(got, why+" · 100 m") {
		t.Fatalf("%d rows, painted %q", len(rows(w2)), got)
	}
	// an error with no list is still an error
	w3, s3 := newFind(t, map[string]string{"a.go": "x\n"})
	w3.SetPaths(func(context.Context, bool) ([]string, error) { return nil, &ListShort{Why: why} })
	s3.quickOpen()
	if got := strings.Join(s3.c.texts, "|"); !strings.Contains(got, "no file index: "+said) {
		t.Fatalf("painted %q", got)
	}
}
