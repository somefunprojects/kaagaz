package gitlist

import (
	"strings"
	"testing"
)

// R117 B 3b re-check (r4), 770199c0c: a warning is read to at most 16
// candidate ends, and an unconfirmed warning is skipped only to the end of
// its first line. A real unreadable folder whose path (legal: every
// component a real name, newlines allowed) holds a warning head and 16 fake
// "/': Permission denied" ends is then a note, and the head inside its
// first component is read as a warning of its own.

const r4head = "warning: could not open directory '"

// r4path: a path below the top, its first component holding a warning head
// that ends in "..", then "x", then 16 components that each start with a
// fake reason.
func r4path() string {
	p := "a\n" + r4head + "../x"
	for i := 0; i < 16; i++ {
		p += "/': Permission denied\ny"
	}
	return p + "/"
}

// Promise: a disk check is never outside the top; a crafted name never
// makes a row outside it.
func TestZZR117b3bR4NoDiskCheckOutsideTop(t *testing.T) {
	real := r4path()
	stderr := []byte(r4head + real + "': Permission denied\n")
	var asked []string
	out, _ := unreadableDirsOn(stderr, func(d string) bool {
		asked = append(asked, d)
		// the real folder, and a locked folder next to the top ("../x")
		return d == real || d == "../x/"
	})
	for _, d := range asked {
		if strings.HasPrefix(d, "../") || strings.Contains(d, "/../") || strings.HasPrefix(d, "/") {
			t.Errorf("disk check outside the top: %q", d)
		}
	}
	for d := range out {
		if strings.HasPrefix(d, "../") {
			t.Errorf("unreadable row outside the top: %q", d)
		}
	}
}

// Promise: a really unreadable folder keeps its row.
func TestZZR117b3bR4RealFolderKeepsRow(t *testing.T) {
	real := "b"
	for i := 0; i < 16; i++ {
		real += "/': Permission denied\ny"
	}
	real += "/"
	stderr := []byte(r4head + real + "': Permission denied\n")
	out, unsure := unreadableDirsOn(stderr, func(d string) bool { return d == real })
	if _, ok := out[real]; !ok {
		t.Errorf("the really unreadable folder has no row; rows %q, notes %q", out, unsure)
	}
}

// Product text is short labels, not sentences (ui-words-editor-speak).
func TestZZR117b3bR4NoteIsTerse(t *testing.T) {
	stderr := []byte(r4head + "gone/': Permission denied\n")
	_, unsure := unreadableDirsOn(stderr, func(string) bool { return false })
	for _, n := range unsure {
		if words := len(strings.Fields(n)); words > 8 {
			t.Errorf("note is a %d-word sentence: %q", words, n)
		}
	}
}
