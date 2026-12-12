package ui

import (
	"strings"
	"testing"
)

// SMALL (regression with t3/walk-word-small): ui/definition.go:751 strips only
// the old " · by name · " prefix from tail. When an unmoved multi-hit by-name
// definition returns plain Fallback "by name" (with or without the index's
// second note), strings.CutPrefix fails to match and the strip/header repeat
// "by name" twice: "2 by name: Helper · by name" or
// "2 by name: Helper · by name (+1 notes)".
func TestZZWalkWordSmallNeonPlainByNameSaidOnce(t *testing.T) {
	for _, c := range []struct {
		name  string
		notes []string
	}{
		{"plain fallback only", nil},
		{"with index parser note", []string{"by name", "definitions from Go files only (go/parser), matched by name"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newDefRigOf(t, r74Files())
			a := r.click("Helper")
			ans := byNameAnswer("by name", "b.go", "c.go")
			ans.Notes = c.notes
			a.answer <- ans
			r.settle()
			msg := r.w.Message()
			if strings.Count(msg, "by name") != 1 {
				t.Fatalf("strip duplicated %q: %q", "by name", msg)
			}
			if got := r.resultTitles(); len(got) != 1 || got[0] != "Helper · by name" {
				t.Fatalf("results tabs %q, want [Helper · by name]", got)
			}
		})
	}
}
