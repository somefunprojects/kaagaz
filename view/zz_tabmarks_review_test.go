package view

import (
	"fmt"
	"strings"
	"testing"
)

// TestZZTabMarksReviewStickyHeaderDrawsTabMarkWhenOn: in a Go file tab, a
// grouped var/type spec (standard gofmt output) starts with a leading tab and
// may also hold an inline tab. When scrolled inside it, the sticky header pins
// that line at row 0 (view/sticky.go paintBand). With tab marks on, that row
// must draw its tab marks (indent guide and "→") just as the unpinned row does.
func TestZZTabMarksReviewStickyHeaderDrawsTabMarkWhenOn(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nvar (\n\tcfg = struct {\t// inline tab\n")
	for i := range 30 {
		fmt.Fprintf(&b, "\t\tf%d int\n", i)
	}
	b.WriteString("\t}{}\n)\n")

	x := newSticky(t, b.String())
	on := true
	x.ed.TabMarks = &on

	// Scroll inside the grouped var spec so line 3 ("\tcfg = struct {\t// inline tab") pins.
	c := x.top(10, 0)
	x.wantBand(3)

	var bandGuides, bandArrows int
	for _, f := range c.fills {
		if f.c == x.ed.Theme.IndentGuide && f.r.Max.X-f.r.Min.X == 1 && f.r.Min.Y >= 0 && f.r.Max.Y <= x.ed.lineH+0.5 {
			bandGuides++
		}
	}
	for _, g := range c.glyphs {
		if g.text == tabGlyph && g.origin.Y >= 0 && g.origin.Y <= x.ed.lineH+0.5 {
			bandArrows++
		}
	}
	if bandGuides != 1 || bandArrows != 1 {
		t.Errorf("with tab marks on, sticky header row for %q drew %d indent guide(s) and %d tab arrow(s); want 1 indent guide and 1 tab arrow",
			x.ed.line(3), bandGuides, bandArrows)
	}
}
