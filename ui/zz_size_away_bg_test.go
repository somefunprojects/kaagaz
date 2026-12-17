package ui

import (
	"strings"
	"testing"
)

// Sizing only: a conflicted background tab of a side on the screen is said,
// with its name, on the key line.
func TestZZSizeAwayBackgroundTab(t *testing.T) {
	w, s := cnSetup(t, "c.go", "a.go")
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["c.go"]))
	w.cfg.Layout = LayoutSplit
	w.focusSide(s.h, paneLeft)
	hint := cnHint(w, s, 1800)
	if !visible(w.lay.body[paneLeft]) || w.sides[paneLeft].cur.file.path != "c.go" {
		t.Fatalf("premise: c.go shown on a side on the screen")
	}
	if !strings.Contains(hint, "a.go: CONFLICT") {
		t.Fatalf("background a.go's conflict not said with its name: %q", hint)
	}
}
