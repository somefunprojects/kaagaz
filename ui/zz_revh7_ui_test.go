package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// rev-h7-ime: a reviewer's attacks at the workspace (the window's gate,
// the real routing). The platform's calls are Gio's, as h7Compose and
// h7Commit make them.

// A composition in a multibuffer excerpt while an agent edits the same
// file elsewhere (below the excerpt, or above the composition inside it):
// promise 3 says it goes on and the commit lands where it began.
func TestRevH7MbAgentEditElsewhere(t *testing.T) {
	for _, where := range []string{"belowTheExcerpt", "aboveInTheExcerpt"} {
		t.Run(where, func(t *testing.T) {
			r := newDefRig(t)
			r.openMb("x.go:1-8", "a.go:1-6")
			r.mbPoint("Helper")
			a := r.w.tabs["a.go"]
			if a == nil {
				t.Fatal("a.go is not open")
			}
			before := a.doc.Buf.Snapshot().Text().String()
			s, e := h7Compose(r)
			_, ed := r.w.MultibufferList().Focused()
			if ed == nil || !ed.Composing() {
				t.Fatal("premise: no composition in the excerpt")
			}
			comp := ed.Doc == a.doc
			off := 0
			if where == "belowTheExcerpt" {
				off = len(a.doc.Buf.Snapshot().Text().String())
			}
			if _, err := a.ed.AgentReplace(off, off, "// agent\n"); err != nil {
				t.Fatal(err)
			}
			r.frame()
			r.frame()
			if _, ed2 := r.w.MultibufferList().Focused(); ed2 != ed || !ed.Composing() {
				t.Fatalf("the agent's edit elsewhere ended the composition (same editor %v, composing %v, line %q)", ed2 == ed, ed.Composing(), r.w.Message())
			}
			h7Commit(r, s, e, "に")
			r.settle()
			x := r.w.tabs["x.go"].doc.Buf.Snapshot().Text().String()
			got := a.doc.Buf.Snapshot().Text().String()
			all := got + x
			if strings.Count(all, "に") != 1 || strings.Contains(all, "ni") {
				t.Fatalf("the commit did not land once where it began: a.go %q", got[:60])
			}
			if !comp {
				return
			}
			if !strings.Contains(got, "// agent\n") || len(got) != len(before)+len("// agent\n")+len("に") {
				t.Fatalf("a.go changed beyond the agent's line and the commit: %q", got[:60])
			}
		})
	}
}

// The close prompt (R85b) opens while the file composes (cmd-W reaches the
// workspace while the input method holds the keys). The file's marked text
// stays as typed; the input method's update and commit, sent before it
// hears, land in neither the prompt nor the file; esc gives the keys back
// and the next plain key lands at the file's caret.
func TestRevH7ClosePromptOpensDuringComposition(t *testing.T) {
	r := newDefRig(t)
	for _, f := range []string{"b.go", "a.go"} {
		if err := r.w.Open(r.h, f, nil); err != nil {
			t.Fatal(err)
		}
		r.settle()
	}
	at := strings.Index(r.text(), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	before := r.text()
	s, e := h7Compose(r)
	r.chord('w', 0)
	if r.w.ModalText() == "" {
		t.Fatalf("premise: no close prompt (line %q)", r.w.Message())
	}
	ti := r.w.TextInput()
	ti.ReplaceText(s, e, "にほ")
	ti.SetMarkedRange(s, s+2)
	ti.SetSelection(s+2, s+2)
	h7Commit(r, s, s+2, "日本")
	r.settle()
	if got := r.text(); strings.Contains(got, "日本") || strings.Contains(got, "にほ") {
		t.Fatalf("the late commit landed in the file: %q", got[:60])
	}
	if got := r.text(); got != before[:at]+"ni"+before[at:] {
		t.Fatalf("the file is %q, want the marked text as typed", got[:60])
	}
	r.press2(port.KeyEscape)
	r.settle()
	if r.w.ModalText() != "" {
		t.Fatal("esc did not keep editing")
	}
	ti = r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "z")
	r.settle()
	if got := r.text(); got != before[:at]+"niz"+before[at:] {
		t.Fatalf("after esc a plain key: %q", got[:60])
	}
}

func (r *defRig) press2(k port.Key) { r.w.Event(r.h, port.KeyEvent{Key: k}) }

// Several cursors in the file, a composition, then the find slot opens
// (the keys move to it): the marked text stays as typed at every
// cursor, no cursor keeps a range over it, and the slot's first key does
// not reach the file.
func TestRevH7SeveralCursorsThenSlotOpens(t *testing.T) {
	r := newDefRig(t)
	text := r.text()
	i := strings.Index(text, "Helper")
	r.w.cur.ed.SelectRange(r.h, i, i)
	r.frame()
	if _, err := r.w.cur.ed.Exec(r.h, "select.addCursorBelow", view.Args{}); err != nil {
		t.Fatal(err)
	}
	r.frame()
	if n := len(r.w.cur.ed.Selections().Ranges()); n != 2 {
		t.Fatalf("premise: %d cursors", n)
	}
	h7Compose(r)
	if !r.w.cur.ed.Composing() {
		t.Fatal("premise: no composition")
	}
	r.w.Run(r.h, CmdFind)
	r.frame()
	if r.w.target() != paneInput {
		t.Fatalf("premise: the find slot does not have the keys (line %q)", r.w.Message())
	}
	for _, rg := range r.w.cur.ed.Selections().Ranges() {
		if !rg.Empty() {
			t.Fatalf("a cursor keeps a range after the composition ended: %v", r.w.cur.ed.Selections().Ranges())
		}
	}
	got := r.text()
	if strings.Count(got, "ni") != 2 {
		t.Fatalf("the marked text is not as typed at both cursors: %q", got[:60])
	}
	ti := r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "q")
	r.settle()
	if r.text() != got {
		t.Fatalf("the slot's key reached the file: %q", r.text()[:60])
	}
}
