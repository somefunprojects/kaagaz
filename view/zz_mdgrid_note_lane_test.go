package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Small: scrollbar.InLane whitelists "mdgrid:" boxes so pressing the right-edge
// scrollbar lane beside a boxed table still scrolls, but does not whitelist
// "mdnote:" boxes, so pressing the lane beside a dim note line is blocked.
func TestZZMdgridInLaneBesideDimNote(t *testing.T) {
	src := "> | a | b |\n> |---|---|\n> | x | y |\n\n" + strings.Repeat("filler\n", 40)
	r := newProse1bRig(t, src, 500, 400)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	var noteY float32
	found := false
	for _, b := range r.ed.boxes {
		if strings.HasPrefix(b.Key, "mdnote:") {
			for y := float32(2); y < 400; y += 2 {
				if k, _, ok := r.ed.BoxAt(port.Point{X: 250, Y: y}); ok && k == b.Key {
					noteY, found = y, true
					break
				}
			}
		}
	}
	if !found {
		t.Fatal("premise: mdnote Box is painted on screen")
	}
	p := port.Point{X: 500 - 3, Y: noteY}
	if !r.ed.InLane(p) {
		t.Fatalf("InLane(%v) false beside the mdnote dim line", p)
	}
}
