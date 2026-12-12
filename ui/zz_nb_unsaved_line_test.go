package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Lines named from outside into a file with unsaved edits (front,
// 2026-11-24): the file opens, never refused, with the caret at the
// BUFFER's line N; one line says "PATH has unsaved edits: line N is counted
// in what you see, the sender counted on disk", and dt's reply says the
// same. Never a mapping of disk lines (R74). A clean file: as before, no
// sentence.

// pkg/a.go on disk (7 lines, the last empty):
//
//	package pkg / "" / // three / // four / "" / func A() {} / ""
//
// unsavedA opens it and types two lines at the top, so the buffer is
//
//	new1 / new2 / package pkg / "" / // three / // four / "" / func A() {} / ""
func ulUnsavedA(t *testing.T, x *controlled) {
	t.Helper()
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowFile, Ref: ref(t, "pkg/a.go:1")}); err != nil {
		t.Fatal(err)
	}
	d := x.s.driver()
	if err := d.GoTo("package pkg"); err != nil {
		t.Fatal(err)
	}
	d.Type("new1\nnew2\n")
	x.s.frame()
	if doc := x.l.W.DocumentOf("pkg/a.go"); doc == nil || !doc.Modified() {
		t.Fatal("premise: pkg/a.go is not unsaved")
	}
}

func ulSentence(path string, n int) string {
	return path + " has unsaved edits: line " + ulItoa(n) + " is counted in what you see, the sender counted on disk"
}

func ulItoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

// caretLine is the file pane's caret line, 1-based, and its text.
func ulCaret(x *controlled) (int, string) {
	ed := x.l.W.cur.ed
	txt := ed.Text()
	at := ed.Selections().Main().Head
	n := strings.Count(txt[:at], "\n") + 1
	ls := strings.LastIndex(txt[:at], "\n") + 1
	le := strings.IndexByte(txt[at:], '\n')
	if le < 0 {
		le = len(txt) - at
	}
	return n, txt[ls : at+le]
}

func ulOpenAt(t *testing.T, x *controlled, spec string) (wire.ViewInfo, error) {
	t.Helper()
	return x.show(t, wire.ShowRequest{Kind: wire.ShowFile, Ref: ref(t, spec), From: wire.Origin{Program: "dt open"}})
}

func TestZZNbUnsavedLineOpenAtBufferLine(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	for _, c := range []struct {
		n    int
		want string
	}{
		{1, "new1"},     // N = 1
		{2, "new2"},     // inside the lines just typed
		{5, "// three"}, // the disk's line 3, not mapped
		{8, "func A() {}"},
		{9, ""}, // past the disk's 7 lines, inside the buffer's 9: not refused
	} {
		v, err := ulOpenAt(t, x, "pkg/a.go:"+ulItoa(c.n))
		if err != nil {
			t.Fatalf("line %d refused: %v", c.n, err)
		}
		if n, text := ulCaret(x); n != c.n || text != c.want || x.l.W.Summary().File != "pkg/a.go" {
			t.Errorf("line %d: caret on %d %q in %s", c.n, n, text, x.l.W.Summary().File)
		}
		if got := x.l.W.Message(); got != ulSentence("pkg/a.go", c.n) {
			t.Errorf("line %d: the strip says %q", c.n, got)
		}
		if v.Note != ulSentence("pkg/a.go", c.n) {
			t.Errorf("line %d: dt hears %q", c.n, v.Note)
		}
		if v.Lines == nil || v.Lines.From != c.n {
			t.Errorf("line %d: reply lines %+v", c.n, v.Lines)
		}
	}
}

// N beyond the buffer's last line: opened, the caret on the last line, the
// sentence and where the caret is.
func TestZZNbUnsavedLineBeyondBuffer(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	v, err := ulOpenAt(t, x, "pkg/a.go:50")
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	if n, _ := ulCaret(x); n != 9 {
		t.Errorf("caret on line %d, want the last (9)", n)
	}
	want := ulSentence("pkg/a.go", 50) + " (what you see has 9 lines: cursor is on the last)"
	if x.l.W.Message() != want || v.Note != want {
		t.Errorf("strip %q, dt %q", x.l.W.Message(), v.Note)
	}
}

// N = 0 is not a line: refused as for a clean file (a bad request, not the
// unsaved rule).
func TestZZNbUnsavedLineZero(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	_, err := x.show(t, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "pkg/a.go", Lines: &wire.LineRange{From: 0, To: 0}}})
	if err == nil {
		t.Fatal("line 0 shown")
	}
}

// dt show with a range (one reference: the file, as dt open shows it).
func TestZZNbUnsavedLineShowRange(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	v, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, "pkg/a.go:5-6")}, From: wire.Origin{Program: "dt show"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := x.l.W.SelectedText(); got != "// three\n// four" {
		t.Errorf("selected %q, want the buffer's lines 5-6", got)
	}
	want := "pkg/a.go has unsaved edits: lines 5-6 are counted in what you see, the sender counted on disk"
	if x.l.W.Message() != want || v.Note != want {
		t.Errorf("strip %q, dt %q", x.l.W.Message(), v.Note)
	}
	// a range running past the disk's end (7) but inside the buffer: not cut
	v, err = x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, "pkg/a.go:7-9")}})
	if err != nil {
		t.Fatal(err)
	}
	if v.Lines == nil || v.Lines.To != 9 || len(v.Refs) != 1 || v.Refs[0].State != wire.Found {
		t.Errorf("reply %+v", v)
	}
}

// Several references, one unsaved and one clean: a results list, not
// promised here (the brief): it shows, and is not refused.
func TestZZNbUnsavedLineShowSeveral(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	v, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, "pkg/a.go:3"), ref(t, Sample+":1")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("several: note %q, strip %q", v.Note, x.l.W.Message())
}

// dt open twice: the same line, the same sentence, each time.
func TestZZNbUnsavedLineOpenTwice(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	for i := range 2 {
		v, err := ulOpenAt(t, x, "pkg/a.go:5")
		if err != nil {
			t.Fatal(err)
		}
		if n, text := ulCaret(x); n != 5 || text != "// three" || v.Note != ulSentence("pkg/a.go", 5) || x.l.W.Message() != v.Note {
			t.Errorf("open %d: caret %d %q, note %q, strip %q", i+1, n, text, v.Note, x.l.W.Message())
		}
	}
}

// The unsaved file in a tab that is not showing: it is shown, at the
// buffer's line.
func TestZZNbUnsavedLineTabNotShowing(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	if _, err := ulOpenAt(t, x, Sample+":1"); err != nil {
		t.Fatal(err)
	}
	if x.l.W.Message() == "" || strings.Contains(x.l.W.Message(), "unsaved") {
		t.Fatalf("a clean file: strip %q", x.l.W.Message())
	}
	v, err := ulOpenAt(t, x, "pkg/a.go:2")
	if err != nil {
		t.Fatal(err)
	}
	if n, text := ulCaret(x); x.l.W.Summary().File != "pkg/a.go" || n != 2 || text != "new2" || v.Note != ulSentence("pkg/a.go", 2) {
		t.Errorf("%s caret %d %q note %q", x.l.W.Summary().File, n, text, v.Note)
	}
}

// The file shown in both sides (cmd-\): the side given the keys has its
// caret at the buffer's line, with the sentence.
func TestZZNbUnsavedLineBothSides(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	x.s.driver().Press("cmd-\\")
	x.s.settle()
	v, err := ulOpenAt(t, x, "pkg/a.go:6")
	if err != nil {
		t.Fatal(err)
	}
	if n, text := ulCaret(x); x.l.W.Summary().File != "pkg/a.go" || n != 6 || text != "// four" || v.Note != ulSentence("pkg/a.go", 6) || x.l.W.Message() != v.Note {
		t.Errorf("%s caret %d %q note %q strip %q", x.l.W.Summary().File, n, text, v.Note, x.l.W.Message())
	}
}

// Undo back to the file's text: a clean file again, no sentence; the
// disk's count refuses past its end as before.
func TestZZNbUnsavedLineUndoToClean(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	d := x.s.driver()
	for i := 0; i < 10 && x.l.W.DocumentOf("pkg/a.go").Modified(); i++ {
		d.Chord('z', 0)
		x.s.frame()
	}
	if x.l.W.DocumentOf("pkg/a.go").Modified() {
		t.Fatal("premise: undo did not reach the file's text")
	}
	v, err := ulOpenAt(t, x, "pkg/a.go:3")
	if err != nil {
		t.Fatal(err)
	}
	if n, text := ulCaret(x); n != 3 || text != "// three" || v.Note != "" || strings.Contains(x.l.W.Message(), "unsaved") {
		t.Errorf("caret %d %q, note %q, strip %q", n, text, v.Note, x.l.W.Message())
	}
	if _, err := ulOpenAt(t, x, "pkg/a.go:9"); !errors.Is(err, wire.ErrNotFound) {
		t.Errorf("past the clean file's end: %v", err)
	}
}

// A change on disk while the person has no edits of his own reloads the
// buffer: the buffer is the file again, so it is clean (Modified compares
// the buffer with the file, whoever edited) and no sentence is said.
func TestZZNbUnsavedLineDiskChangeIsNotUnsaved(t *testing.T) {
	x := newControlled(t)
	if _, err := ulOpenAt(t, x, "pkg/a.go:1"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(x.root, "pkg", "a.go")
	if err := os.WriteFile(p, []byte("agent\npackage pkg\n\n// three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	x.s.until("the reload", func() bool { return strings.HasPrefix(x.l.W.cur.ed.Text(), "agent\n") })
	v, err := ulOpenAt(t, x, "pkg/a.go:4")
	if err != nil {
		t.Fatal(err)
	}
	if n, text := ulCaret(x); n != 4 || text != "// three" || v.Note != "" || strings.Contains(x.l.W.Message(), "unsaved") {
		t.Errorf("caret %d %q, note %q, strip %q", n, text, v.Note, x.l.W.Message())
	}
}

// A clean file: exactly as today, no sentence.
func TestZZNbUnsavedLineCleanUnchanged(t *testing.T) {
	x := newControlled(t)
	v, err := ulOpenAt(t, x, "pkg/a.go:3")
	if err != nil {
		t.Fatal(err)
	}
	if v.Note != "" || !strings.Contains(x.l.W.Message(), "pkg/a.go:3 shown") {
		t.Errorf("note %q strip %q", v.Note, x.l.W.Message())
	}
	if _, err := ulOpenAt(t, x, "pkg/a.go:8"); !errors.Is(err, wire.ErrNotFound) {
		t.Errorf("past a clean file's end: %v", err)
	}
}

// A CRLF file and a non-ASCII path.
func TestZZNbUnsavedLineCRLFAndNonASCII(t *testing.T) {
	x := newControlled(t)
	name := "pkg/ünï.txt"
	if err := os.WriteFile(filepath.Join(x.root, filepath.FromSlash(name)), []byte("one\r\ntwo\r\nthree\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ulOpenAt(t, x, name+":1"); err != nil {
		t.Fatal(err)
	}
	d := x.s.driver()
	if err := d.GoTo("one"); err != nil {
		t.Fatal(err)
	}
	d.Type("zero\r\n")
	x.s.frame()
	v, err := ulOpenAt(t, x, name+":3")
	if err != nil {
		t.Fatal(err)
	}
	if n, text := ulCaret(x); n != 3 || strings.TrimSuffix(text, "\r") != "two" || v.Note != ulSentence(name, 3) {
		t.Errorf("caret %d %q, note %q", n, text, v.Note)
	}
}

// The host's Open (Workspace.Open, what embed and the fyne host call) at
// a line of the unsaved file: the buffer's line and the sentence.
func TestZZNbUnsavedLineHostOpen(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	if _, err := ulOpenAt(t, x, Sample+":1"); err != nil {
		t.Fatal(err)
	}
	if err := x.l.W.Open(x.s.h, "pkg/a.go", &wire.LineRange{From: 5, To: 5}); err != nil {
		t.Fatal(err) // open already: shown at once
	}
	x.s.frame()
	if n, text := ulCaret(x); n != 5 || text != "// three" || x.l.W.Message() != ulSentence("pkg/a.go", 5) {
		t.Errorf("caret %d %q strip %q", n, text, x.l.W.Message())
	}
}

// An input method's composition open in the file when dt open names a line
// of it: the caret lands on the buffer's line and the sentence is said.
func TestZZNbUnsavedLineDuringComposition(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	d := x.s.driver()
	if err := d.GoTo("func A"); err != nil {
		t.Fatal(err)
	}
	ti := x.l.W.TextInput()
	a, _ := ti.Selection()
	ti.ReplaceText(a, a, "か")
	ti.SetMarkedRange(a, a+len("か"))
	v, err := ulOpenAt(t, x, "pkg/a.go:5")
	if err != nil {
		t.Fatal(err)
	}
	if n, text := ulCaret(x); n != 5 || text != "// three" || v.Note != ulSentence("pkg/a.go", 5) || x.l.W.Message() != v.Note {
		t.Errorf("caret %d %q, note %q, strip %q", n, text, v.Note, x.l.W.Message())
	}
	if a, b, ok := x.l.W.TextInput().MarkedRange(); ok {
		t.Logf("marked after the jump: [%d,%d)", a, b)
	}
}

// A host's Open and dt show in the same frame: whichever is shown, the
// caret is on that buffer line and the strip's last word is its sentence.
func TestZZNbUnsavedLineHostAndDtSameFrame(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	for _, hostFirst := range []bool{false, true} {
		done := make(chan error, 1)
		dt := func() {
			go func() {
				_, err := x.c.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, "pkg/a.go:5-6")}})
				done <- err
			}()
		}
		if !hostFirst {
			dt()
		}
		if err := x.l.W.Open(x.s.h, "pkg/a.go", &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		if hostFirst {
			dt()
		}
		if err := x.pump(t, func() error { return <-done }); err != nil {
			t.Logf("dt: %v", err) // superseded by the host's is allowed
		}
		x.s.settle()
		n, text := ulCaret(x)
		var want string
		switch {
		case n == 2 && text == "new2":
			want = ulSentence("pkg/a.go", 2)
		case n == 5 || n == 6:
			want = "pkg/a.go has unsaved edits: lines 5-6 are counted in what you see, the sender counted on disk"
		default:
			t.Fatalf("host first %v: caret %d %q", hostFirst, n, text)
		}
		if x.l.W.Message() != want {
			t.Errorf("host first %v: caret %d, strip %q, want %q", hostFirst, n, x.l.W.Message(), want)
		}
	}
}

// Another writer's edit merged beside the person's unsaved typing: the
// buffer is still unsaved; dt open lands on the buffer's line, with the
// sentence.
func TestZZNbUnsavedLineAgentEditMerged(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	p := filepath.Join(x.root, "pkg", "a.go")
	if err := os.WriteFile(p, []byte("package pkg\n\n// three\n// four\n\nfunc A() {}\n// agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	x.s.until("the merge", func() bool {
		return strings.Contains(x.l.W.DocumentOf("pkg/a.go").Buf.Snapshot().Text().String(), "// agent")
	})
	if !x.l.W.DocumentOf("pkg/a.go").Modified() {
		t.Fatal("premise: the person's lines went with the merge")
	}
	v, err := ulOpenAt(t, x, "pkg/a.go:9")
	if err != nil {
		t.Fatal(err)
	}
	if n, text := ulCaret(x); n != 9 || text != "// agent" || v.Note != ulSentence("pkg/a.go", 9) {
		t.Errorf("caret %d %q note %q (text %q)", n, text, v.Note, x.l.W.cur.ed.Text())
	}
}
