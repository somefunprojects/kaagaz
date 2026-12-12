package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// h7 attacks (the manager's list on top of design 18's (d)), at the
// workspace: the platform is Gio as zzr3Gio has it, the routing is real.

// h7Compose leaves "ni" marked where the keys are, as Gio's setMarkedText
// does: the platform's selection replaced, then marked; then a frame.
func h7Compose(r *defRig) (int, int) {
	ti := r.w.TextInput()
	a, b := ti.Selection()
	s := min(a, b)
	ti.ReplaceText(s, max(a, b), "ni")
	ti.SetMarkedRange(s, s+2)
	ti.SetSelection(s+2, s+2)
	r.frame()
	return s, s + 2
}

// h7Commit is Gio's insertText of the composition's range, then a frame.
func h7Commit(r *defRig, s, e int, text string) {
	ti := r.w.TextInput()
	ti.ReplaceText(s, e, text)
	ti.SetMarkedRange(-1, -1)
	ti.SetSelection(s+len([]rune(text)), s+len([]rune(text)))
	r.frame()
}

// The right-click (a secondary press: on this branch the menu's press is a
// press like any other) during a composition in the comment box: the
// commit sent before and after the platform hears lands in neither text.
func TestH7AttackSecondaryPressBoxToCode(t *testing.T) {
	for _, frame := range []bool{false, true} {
		r := newDefRig(t)
		before := r.text()
		h7ComposeInBox(t, r)
		if !r.w.comp.ed.Composing() {
			t.Fatal("premise: no composition in the box")
		}
		p := r.point("Other")
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonSecondary})
		if frame {
			r.frame()
		}
		h7Commit(r, 0, 2, "に")
		if got := r.text(); got != before {
			t.Fatalf("frame=%v: the comment box's composition landed in the code: starts %q", frame, got[:12])
		}
		if strings.Contains(r.text(), "に") {
			t.Fatalf("frame=%v: the commit is in the code", frame)
		}
	}
}

// A composition in the file, then a secondary press elsewhere in the same
// file: the marked text stays as typed where it began; the commit the
// platform sends afterwards lands nowhere.
func TestH7AttackSecondaryPressInTheFile(t *testing.T) {
	r := newDefRig(t)
	at := strings.Index(r.text(), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	s, e := h7Compose(r)
	if !r.w.cur.ed.Composing() {
		t.Fatal("premise: no composition in the file")
	}
	p := r.point("Other")
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonSecondary})
	h7Commit(r, s, e, "に")
	got := r.text()
	if strings.Count(got, "ni") != 1 || !strings.Contains(got, "niHelper") || strings.Contains(got, "に") {
		t.Fatalf("after a press away: %q, want the marked text as typed where it began and no commit", got[:60])
	}
	if strings.Contains(got, "Othe") && !strings.Contains(got, "Other") {
		t.Fatalf("the press's place lost a letter: %q", got)
	}
}

// A composition in a slot (find, quick open, go to line), then the slot's
// target changes under it: another file is shown (the slot closes), or an
// agent edits the file it is over (the slot stays). Whatever the platform
// sends for the slot's composition afterwards lands in no file.
func TestH7AttackSlotTargetChanges(t *testing.T) {
	for _, slot := range []string{CmdFind, CmdQuickOpen, CmdGoToLine} {
		for _, change := range []string{"otherFile", "agentEdit"} {
			t.Run(slot+"/"+change, func(t *testing.T) {
				r := newDefRig(t)
				b := r.w.Open(r.h, "b.go", nil)
				if b != nil {
					t.Fatal(b)
				}
				r.settle()
				r.w.Open(r.h, "a.go", nil)
				r.settle()
				texts := func() map[string]string {
					out := map[string]string{}
					for name, tb := range r.w.tabs {
						out[name] = tb.doc.Buf.Snapshot().Text().String()
					}
					return out
				}
				r.w.Run(r.h, slot)
				r.frame()
				if r.w.inp == nil {
					t.Fatal("no slot")
				}
				s, e := h7Compose(r)
				if !r.w.inp.ed.Composing() {
					t.Fatal("premise: no composition in the slot")
				}
				switch change {
				case "otherFile":
					if err := r.w.Open(r.h, "b.go", nil); err != nil {
						t.Fatal(err)
					}
				case "agentEdit":
					if _, err := r.w.tabs["a.go"].ed.AgentReplace(0, 0, "// agent\n"); err != nil {
						t.Fatal(err)
					}
				}
				want := texts()
				h7Commit(r, s, e, "に")
				r.settle()
				for name, got := range texts() {
					if strings.Contains(got, "に") || strings.Contains(got, "ni") || got != want[name] {
						t.Errorf("%s changed under the slot's commit: %q", name, got)
					}
				}
			})
		}
	}
}
