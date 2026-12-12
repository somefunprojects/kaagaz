package ui

import (
	"strings"
	"testing"
)

// Promise 2 at 320 px (R71 narrow widths): the box always says how many
// ("2 of 3", or "no matches"). At a 320 px window the file pane is about
// 160 px; the field keeps 6 sides and the count is cut to nothing, so the
// person types with no word of how many matches, or of none.
func TestZZRevFindCountGoneAt320(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.size.X = 320
	w.cur.ed.SelectRange(s.h, 12, 12)
	s.chord('f', 0)
	s.typ("beta")
	s.frame()
	painted := strings.Join(s.c.texts, "|")
	if w.FindCount() != "2 of 3" {
		t.Fatalf("count %q", w.FindCount())
	}
	if !strings.Contains(painted, "2 of 3") && !strings.Contains(painted, "2/3") {
		t.Errorf("320 px: the count is not painted: %q", painted)
	}
	s.typ("x")
	s.frame()
	painted = strings.Join(s.c.texts, "|")
	if !strings.Contains(painted, "no match") {
		t.Errorf("320 px: \"no matches\" is not painted: %q", painted)
	}
}
