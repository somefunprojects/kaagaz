package view

import "testing"

// When the header is narrow, crumbs must survive in the order: file name,
// declaration, nearest directory. With Yield counters ("saved", "Ln 3, Col 4")
// and a short nearest directory ("ui") that is narrower than the declaration's
// minimum cut, LayoutHeader checks len(l.Crumbs) > 0 before l.Decl.W > 0 and
// returns without folding the Yield counters — dropping the declaration crumb
// while keeping both the nearest directory and the Yield counters.
func TestZZNeonNarrowHeaderKeepsDeclBeforeDirAndYield(t *testing.T) {
	th := Theme{}.Resolve()
	h := HeaderSpec{
		Help:   true,
		Crumbs: []string{"root", "ui"},
		Name:   "a.go",
		Decl:   "func VeryLongDeclarationName",
		Counters: []Counter{
			{Text: "saved", Yield: true},
			{Text: "Ln 3, Col 4", Quiet: true, Yield: true},
		},
	}

	// Scan widths looking for any width where the nearest directory survived
	// without the declaration, even though folding the Yield counters would
	// have given enough room for the declaration.
	for w := float32(120); w <= 600; w += 2 {
		l := LayoutHeader(&th, w, h, mono)
		if len(l.Crumbs) > 0 && l.Decl.W == 0 {
			// Check whether the declaration fits at this same width without Yield counters.
			noYield := h
			noYield.Counters = nil
			lNoYield := LayoutHeader(&th, w, noYield, mono)
			if lNoYield.Decl.W > 0 {
				t.Fatalf("at width %.0f: header kept dir %q and counters %+v while dropping decl %q, "+
					"even though folding Yield counters fits decl %q (and crumbs %+v)",
					w, l.Crumbs[0].Text, l.Counters, h.Decl, lNoYield.Decl.Text, lNoYield.Crumbs)
			}
		}
	}
}
