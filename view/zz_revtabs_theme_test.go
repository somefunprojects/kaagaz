package view

// Review rev-tabs (R48(2), commit d15b628): a tab's mark must be visible
// wherever the review pane draws it, and a host theme that makes it
// invisible must be caught by the theme's check.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// MEDIUM: IndentGuide is derived as Text at 16 %/14 % composited over
// Canvas, an opaque colour, and drawn over whatever band the row has
// (Frame paints selection and decorations, then paintTabs). Over the
// selection, comment ranges and the undo target it is the band's own
// lightness: light theme, guide on selection 1.01:1, on a draft range
// 1.004:1, so a tab under a selection is drawn like a space. The bar here
// is low (1.1:1; the guide on bare canvas is 1.32:1 light, 1.54:1 dark).
func TestZZRevTabsGuideVisibleOnEveryBand(t *testing.T) {
	const need = 1.1
	for _, dark := range []bool{true, false} {
		r := DefaultTheme(dark).Resolve()
		for _, b := range []struct {
			n string
			c port.Color
		}{
			{"canvas", r.Canvas}, {"selection", r.Tints.Selection}, {"selected row", r.Tints.SelectedRow},
			{"added tint", r.Tints.AddedTint}, {"removed tint", r.Tints.RemovedTint},
			{"added emphasis", r.Tints.AddedEmphasis}, {"removed emphasis", r.Tints.RemovedEmphasis},
			{"comment wash", r.Tints.CommentWash}, {"draft range", r.Tints.Draft}, {"sent range", r.Tints.Sent},
			{"done range", r.Tints.Done}, {"composing range", r.Tints.Composing}, {"undo target", r.Tints.UndoTarget},
		} {
			if c := Contrast(r.IndentGuide, b.c); c < need {
				t.Errorf("dark=%v: indent guide %08x on %s %08x is %.3f:1 (< %.1f): the tab is not visibly distinct from a space there",
					dark, uint32(r.IndentGuide), b.n, uint32(b.c), c, need)
			}
			if c := Contrast(r.TabMark, b.c); c < need {
				t.Errorf("dark=%v: tab mark on %s is %.3f:1", dark, b.n, c)
			}
		}
	}
}

// MEDIUM: Theme.Check, the one place a host's theme is judged, has no pair
// for IndentGuide or TabMark: a host that sets both to its canvas colour
// makes every tab in the review pane invisible and Check reports nothing.
func TestZZRevTabsCheckSeesInvisibleTabRoles(t *testing.T) {
	th := DefaultTheme(true)
	th.IndentGuide, th.TabMark = th.Canvas, th.Canvas
	for _, is := range th.Check() {
		s := strings.ToLower(is.Pair)
		if strings.Contains(s, "tab") || strings.Contains(s, "guide") {
			return
		}
	}
	t.Fatalf("Check reports no issue for IndentGuide = TabMark = Canvas (%08x): tabs drawn in the canvas colour pass", uint32(th.Canvas))
}
