package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A range that starts inside the buffer and runs past its end: the caret
// cannot be on lines 8-20 of a 9-line buffer, so the sentence must say how
// many lines there are (the promise: "past the buffer's end the sentence
// adds how many lines there are"), not claim lines 8-20 are what you see.
func TestZZRev1UlRangeCrossesEnd(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	v, err := ulOpenAt(t, x, "pkg/a.go:8-20")
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	for what, s := range map[string]string{"strip": x.l.W.Message(), "dt": v.Note} {
		if !strings.Contains(s, "lines 8-20") || !strings.Contains(s, "has 9 lines") {
			t.Errorf("%s says %q: lines 8-20 named, not that what you see has 9 lines", what, s)
		}
	}
}

// The file deleted on disk while its buffer holds unsaved edits: the buffer
// is unsaved, so dt open at a line opens it at the buffer's line, never
// refused (the promise), with the sentence.
func TestZZRev1UlDeletedOnDiskWithEdits(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	if err := os.Remove(filepath.Join(x.root, "pkg", "a.go")); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	if d := x.l.W.DocumentOf("pkg/a.go"); d == nil || !d.Modified() {
		t.Skip("premise: the buffer is not kept unsaved after a delete")
	}
	v, err := ulOpenAt(t, x, "pkg/a.go:2")
	if err != nil {
		t.Fatalf("the unsaved buffer's line 2 refused: %v", err)
	}
	if n, text := ulCaret(x); n != 2 || text != "new2" {
		t.Errorf("caret %d %q", n, text)
	}
	if v.Note != ulSentence("pkg/a.go", 2) {
		t.Errorf("dt hears %q", v.Note)
	}
}

// A long path at a narrow width: what is painted must still say the file
// has unsaved edits and which line is counted in what you see.
func TestZZRev1UlLongPathNarrow(t *testing.T) {
	x := newControlled(t)
	long := "pkg/" + strings.Repeat("very_long_directory_name/", 6) + "b.go"
	if err := os.MkdirAll(filepath.Join(x.root, filepath.Dir(long)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(x.root, long), []byte("package pkg\n\nfunc B() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ulOpenAt(t, x, long+":1"); err != nil {
		t.Fatal(err)
	}
	d := x.s.driver()
	if err := d.GoTo("package pkg"); err != nil {
		t.Fatal(err)
	}
	d.Type("new1\n")
	x.s.frame()
	x.s.size.X = 600
	if _, err := ulOpenAt(t, x, long+":2"); err != nil {
		t.Fatal(err)
	}
	x.s.c.keep = true
	x.s.frame()
	x.s.frame()
	all := strings.Join(x.s.c.texts, "\x00")
	if !strings.Contains(all, "unsaved edits") || !strings.Contains(all, "line 2") {
		var near []string
		for _, s := range x.s.c.texts {
			if strings.Contains(s, "counted") || strings.Contains(s, "unsaved") || strings.Contains(s, "…") {
				near = append(near, s)
			}
		}
		t.Errorf("at 600 px the strip does not paint both \"unsaved edits\" and \"line 2\"; painted: %q", near)
	}
}
