package ui

// rev-calib, promise 5 and the caret window (60c71c5): the caret in a
// reference never names a piece of it.

import (
	"strings"
	"testing"
)

// BIG, older, not mended by 60c71c5: findRef searches the line for PATH:FROM
// as a substring, so it finds one reference inside another, and its window
// test misses a range cut to N-N (ui/hooks.go, findRef).
func TestZZRevcalibReferenceIsNeverAPieceOfTheOneUnderTheCaret(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n"})
	long := strings.Repeat("d/", 123) + "xx.go" // the range's last digit is just past the window
	for _, c := range []struct{ name, line, at, want string }{
		{"a longer line number", "see b.go:1 and b.go:12", "b.go:12", "b.go:12"},
		{"a longer path", "see b.go:3 and dir/b.go:3", "dir/b.go:3", "dir/b.go:3"},
		{"the line of a range named before", "see b.go:3-5 and b.go:3 here", "b.go:3 here", "b.go:3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ed := w.FileEditor()
			ed.ReplaceText(0, ed.Len(), c.line)
			at := strings.Index(c.line, c.at)
			for off := at + len(c.want); off >= at; off-- {
				ed.SelectRange(s.h, off, off)
				s.frame()
				r, ok := w.refUnderCaret()
				if !ok || r.String() != c.want {
					t.Fatalf("caret at byte %d of %q, in %q: the reference given is %q (%v)", off, c.line, c.want, r.String(), ok)
				}
			}
		})
	}
	t.Run("a range the window cuts", func(t *testing.T) {
		for pad := range 8 {
			p := strings.Repeat("e", pad) + long
			line := p + ":1-15 tail"
			ed := w.FileEditor()
			ed.ReplaceText(0, ed.Len(), line)
			for off := range len(p) {
				ed.SelectRange(s.h, off, off)
				if r, ok := w.refUnderCaret(); ok && r.String() != p+":1-15" {
					t.Fatalf("path of %d bytes, caret %d: %q given for %q", len(p), off, r.String()[len(p):], ":1-15")
				}
			}
		}
	})
}
