// Promise checked (review 1 of ui): the keys of HOUR.md reach the right pane in a window too
// narrow for two panes (cmd-2 n m enter, cmd-1 typing, F2), and typing never lands in the
// review text. Repro: resize to 110x400, cmd-2, n, m, enter, type. (Ported when the plain-text
// pane was retired: n m is the item and cmd-E, enter is esc.)
package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func TestZZReview1KeysReachThePaneInANarrowWindow(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	d.GoTo("func Dist")
	d.Type("// one\n")
	d.Chord('S', 0)
	s.until("an item", func() bool { return l.W.Summary().Total >= 1 && !l.W.Busy() })
	s.size = port.Point{X: 110, Y: 400}
	s.frame()
	review := l.W.ReviewText()
	d.Chord('R', port.ModAlt)
	s.frame()
	if l.W.Focus() != "review" || !visible(l.W.reviewRect()) {
		t.Fatalf("cmd-2 in a narrow window: focus %s, review pane %v", l.W.Focus(), l.W.reviewRect())
	}
	// Changed (plain text retired): the item, then its mark key (was n m)
	if err := l.W.ShowReviewItem(s.h, 0); err != nil {
		t.Fatal(err)
	}
	s.frame()
	file := l.W.Text()
	d.Press("ctrl-alt-E")
	s.settle()
	if r := l.W.Summary().Reviewed; r != 1 {
		t.Fatalf("cmd-E in the review pane marked %d items: %q", r, l.W.Message())
	}
	if l.W.ReviewText() == review || l.W.Text() != file {
		t.Fatal("the mark key changed the excerpt's file, or the review's text did not show the mark")
	}
	// Changed (plain text retired): esc goes back to the file (was enter, the jump)
	d.Key(port.KeyEscape, 0)
	s.frame()
	if l.W.Focus() != "file" || !visible(l.W.fileRect()) {
		t.Fatalf("esc in the review pane: focus %s, file pane %v", l.W.Focus(), l.W.fileRect())
	}
	before := l.W.Text()
	d.Type("Z")
	if l.W.Text() == before {
		t.Fatal("typing after the jump did not reach the file")
	}
	d.Key(port.KeyF2, 0)
	s.settle()
	if strings.Contains(l.W.ReviewText(), "Z") && !strings.Contains(l.W.Text(), "Z") {
		t.Fatal("a typed letter reached the review text")
	}
}
