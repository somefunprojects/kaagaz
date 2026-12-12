package ui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// rev11g, R71 "when narrow the crumbs give way before the file name's 10
// characters", SMALL: placeCrumbs counts the unsaved mark ("  ●") among
// the ten, so in an unsaved file the arrows stay while the file's own name
// is down to 7 characters.
func TestZZRev11gArrowsGiveWayBeforeTheUnsavedNamesTen(t *testing.T) {
	const name = "offscreen_surface_test.go"
	w, s := rev11gTree(t, port.Point{X: 1280, Y: 800}, name)
	s.pressCrumb("pkg")
	s.click(s.rowAt(name), 1)
	s.settle()
	(*textRouter)(w).ReplaceText(0, 0, "z")
	for x := float32(1600); x >= 300; x -= 4 {
		s.size.X = x
		s.frame()
		l := w.lay.fileHead
		if l.Prev.W == 0 || l.Name.W == 0 {
			continue
		}
		own := strings.ReplaceAll(strings.TrimSuffix(l.Name.Text, "  ●"), "…", "")
		if n := utf8.RuneCountInString(own); n < view.MinName {
			t.Fatalf("at %v px the arrows stay and the name is %q: %d of the file's characters, want %d", x, l.Name.Text, n, view.MinName)
		}
	}
}
