package view

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Reviewer's attacks on enter's blanks (DECISIONS E5a, tf-autoindent).

func revaiFile(t *testing.T, name, text string) (*harness, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	writeFile(t, p, text, 0o644)
	return openFile(t, filestore.Local{}, p), p
}

// A save right after an undo must not throw away the redo: the person
// presses cmd-shift-Z after cmd-S and gets his second enter back.
func TestRevaiSaveAfterUndoKeepsRedo(t *testing.T) {
	x, _ := revaiFile(t, "a.go", "\tx := 1\n")
	x.setSel(0, selection.Caret(len("\tx := 1")))
	x.do("edit.newline")
	x.pause(5 * time.Second)
	x.do("edit.newline")
	x.wantAt("\tx := 1\n\n\t|\n")
	x.do("edit.undo")
	x.wantAt("\tx := 1\n\t|\n")
	x.save(false)
	x.do("edit.redo")
	x.wantText("\tx := 1\n\n\t\n")
}

// Same through focus loss: undo, switch to another app, come back, redo.
func TestRevaiFocusLossAfterUndoKeepsRedo(t *testing.T) {
	x := newHarness(t, "\tx := 1\n")
	x.setSel(0, selection.Caret(len("\tx := 1")))
	x.do("edit.newline")
	x.pause(5 * time.Second)
	x.do("edit.newline")
	x.do("edit.undo")
	x.wantAt("\tx := 1\n\t|\n")
	x.ed.Event(x.host, port.FocusEvent{Focused: false})
	x.ed.Event(x.host, port.FocusEvent{Focused: true})
	x.do("edit.redo")
	x.wantText("\tx := 1\n\n\t\n")
}

// After a save the caret is drawn at the indent; an IME composition there
// must land at the indent too (as typing does), not at column 0, and its
// text must not eat the blanks.
func TestRevaiIMEAfterSave(t *testing.T) {
	x, _ := revaiFile(t, "a.go", "func f() {\n}\n")
	x.setSel(0, selection.Caret(10))
	x.do("edit.newline")
	x.save(false)
	a, b := x.ed.Selection()
	x.ed.ReplaceText(a, b, "k")
	a2, _ := x.ed.Selection()
	x.ed.SetMarkedRange(a2-1, a2)
	x.ed.ReplaceText(a2-1, a2, "漢字")
	x.ed.SetMarkedRange(0, 0)
	x.wantText("func f() {\n\t漢字\n}\n")
}

// A paste after a save lands at the drawn indent.
func TestRevaiPasteAfterSave(t *testing.T) {
	x, _ := revaiFile(t, "a.go", "func f() {\n}\n")
	x.setSel(0, selection.Caret(10))
	x.do("edit.newline")
	x.save(false)
	x.host.clip = "y()"
	x.do("clipboard.paste")
	x.wantText("func f() {\n\ty()\n}\n")
}

// Two views of one file: the blanks view A types back (after its focus
// loss took them out) must not join the undo group of the person's typing
// in view B. One undo takes back one step: the newest (A's q), never B's
// "hello" with it.
func TestRevaiTypeBackDoesNotJoinOtherViewsGroup(t *testing.T) {
	x := enterAt(t, "func f() {|\n}\nzzz\n")
	b := NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	y := &harness{t: t, ed: b, doc: x.doc, host: &nopHost{}, now: x.now}
	y.frame()
	x.ed.Event(x.host, port.FocusEvent{Focused: false}) // the person goes to view B
	y.ed.Event(y.host, port.FocusEvent{Focused: true})
	y.setSel(0, selection.Caret(len(y.text())))
	y.typ("hello")
	y.ed.Event(y.host, port.FocusEvent{Focused: false})
	x.ed.Event(x.host, port.FocusEvent{Focused: true})
	x.typ("q") // types back the blanks in view A, then q
	x.wantText("func f() {\n\tq\n}\nzzz\nhello")
	x.ed.Event(x.host, port.FocusEvent{Focused: false})
	y.ed.Event(y.host, port.FocusEvent{Focused: true})
	y.do("edit.undo")
	if got := y.text(); !strings.HasSuffix(got, "hello") || strings.Contains(got, "q") {
		t.Fatalf("after one undo: %q; want q gone and hello kept (one step)", got)
	}
}

// Cost: a 200,000-line file, 8,000 cursors pressing enter, then frames and
// keystrokes. Each must stay well under a frame.
func TestRevaiCostManyCursors(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("big input")
	}
	var sb strings.Builder
	for i := range 200_000 {
		sb.WriteString("\tfunc f")
		sb.WriteString(strings.Repeat("x", i%7))
		sb.WriteString("() {\n")
	}
	x := newHarness(t, sb.String())
	var rs []selection.Range
	off := 0
	for i := range 200_000 {
		ln := len("\tfunc f") + i%7 + len("() {")
		if i%25 == 0 {
			rs = append(rs, selection.Caret(off+ln))
		}
		off += ln + 1
	}
	x.setSel(0, rs...)
	t0 := time.Now()
	x.do("edit.newline")
	enter := time.Since(t0)
	if len(x.ed.auto) != len(rs) {
		t.Fatalf("markers %d want %d", len(x.ed.auto), len(rs))
	}
	t0 = time.Now()
	x.frame()
	fr := time.Since(t0)
	t0 = time.Now()
	x.do("cursor.charLeft") // every caret stays on its line
	key := time.Since(t0)
	t0 = time.Now()
	x.do("cursor.lineDown") // every caret leaves: 2000 removals
	leave := time.Since(t0)
	t.Logf("enter %v frame %v key %v leave %v (base 7dff9960 on this machine: frame 0.27ms)", enter, fr, key, leave)
	// a frame (blink, scroll) with 8,000 markers: the check is one pass
	// over carets per marker, quadratic; base editor's frame is 0.3 ms here
	if fr > loadbudget.Budget(4*time.Millisecond) {
		t.Errorf("frame took %v with %d cursors on auto lines", fr, len(rs))
	}
}
