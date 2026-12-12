package ui

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Suspicion 7: the crumbs' dropdown is open; the person right-clicks a
// file's row in it. Only a primary click chooses a row (a right-click has
// no menu here, R87's spirit: a closing gesture does nothing else); the
// file shown must not change.
func TestZZNbSuspRightClickInDropdownOpensNothing(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "pkg/a.go", "pkg/a.go", "zz.txt")
	s.frame()
	s.pressCrumb(filepath.Base(top))
	at := s.rowAt("zz.txt")
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1, Button: port.ButtonSecondary})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at, Button: port.ButtonSecondary})
	s.settle()
	if f := w.Summary().File; f != "pkg/a.go" {
		t.Errorf("a right-click on the dropdown's row opened %q", f)
	}
}
