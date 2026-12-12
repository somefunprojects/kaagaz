package ui

// Reviewer attacks on find references (rev-nav-refs): every dropped hit
// counted in the painted line, at narrow widths too.

import (
	"fmt"
	"strings"
	"testing"
)

func TestRevRefsEveryDropKindPaintedNarrow(t *testing.T) {
	for _, px := range []float32{360, 480, 800, 1600} {
		for _, onePane := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v/onePane=%v", px, onePane), func(t *testing.T) {
				r := newRefsRig(t, landFiles())
				r.size.X = px
				if onePane {
					r.w.cfg.Layout = LayoutFile
				}
				r.frame()
				a := r.run(CmdReferences, "Helper")
				v := goplsHits(useA, declB, declC)
				v.Groups[0].Count = 5 // two past the cap
				v.Dropped, v.Outside = 4, 1
				a.answer <- v
				r.settle()
				r.c.keep = true
				r.frame()
				r.frame()
				all := strings.Join(r.c.texts, "\n")
				if px < 480 { // manager ruling: the breakdown may go; the minimum is the count and the total
					min := false
					for _, s := range r.c.texts {
						min = min || strings.HasPrefix(s, "3 ") && strings.Contains(s, "6 not shown")
					}
					if !min {
						t.Fatalf("count and total not painted at %v px (said %q): %q", px, r.w.Message(), r.c.texts)
					}
					return
				}
				for _, want := range []string{"1 not shown", "5 not shown"} {
					if !strings.Contains(all, want) {
						t.Fatalf("%q not painted at %v px (said %q): %q", want, px, r.w.Message(), r.c.texts)
					}
				}
			})
		}
	}
}

// While gopls warms the index answers by name: the label is painted, not
// only kept in the strip's text, at an ordinary width.
func TestRevRefsIndexLabelPainted(t *testing.T) {
	for _, px := range []float32{800, 1100, 2400} {
		t.Run(fmt.Sprint(px), func(t *testing.T) {
			r := newRefsRig(t, landFiles())
			r.size.X = px
			r.frame()
			a := r.run(CmdReferences, "Helper")
			v := goplsHits(useA, declB, declC)
			v.Layer, v.Fallback = "index", "gopls is starting"
			a.answer <- v
			r.settle()
			if !strings.Contains(r.w.Message(), "by name, not by type") {
				t.Fatalf("premise: %q", r.w.Message())
			}
			r.c.keep = true
			r.frame()
			r.frame()
			if !strings.Contains(strings.Join(r.c.texts, "\n"), "by name") {
				t.Fatalf("an index answer painted as if by type at %v px (said %q)", px, r.w.Message())
			}
		})
	}
}
