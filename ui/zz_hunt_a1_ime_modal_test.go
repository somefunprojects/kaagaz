package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Angle 1 — R91 IME composition + R95 close modal opened directly (MayClose,
// OpenCloseModal, or clicking a dirty tab's close button).
// OpenCloseModal and chooseClose(ChooseCancel) never call syncFocus, so the
// active editor keeps focused=true and Composing()=true while the modal is up.
// When the platform commits/closes its composition while the modal is up and
// the user then cancels the modal, the editor is left stuck in Composing()=true
// with every editing key (Backspace, arrows, undo) dead.
func TestZZHuntA1IMECloseModalLeavesEditorStuckComposing(t *testing.T) {
	cases := []struct {
		name      string
		openModal func(t *testing.T, r *defRig)
	}{
		{
			name: "MayClose",
			openModal: func(t *testing.T, r *defRig) {
				if r.w.MayClose() {
					t.Fatal("premise: MayClose returned true on dirty file")
				}
			},
		},
		{
			name: "OpenCloseModal",
			openModal: func(t *testing.T, r *defRig) {
				r.w.OpenCloseModal(r.h, CloseHostClose, nil, func(Outcome) {})
			},
		},
		{
			name: "TabCloseButton",
			openModal: func(t *testing.T, r *defRig) {
				// Click the close slot on a.go's tab in paneLeft's strip.
				sl := &r.w.lay.strips[paneLeft]
				var closePt port.Point
				found := false
				for _, p := range sl.tabStrip.Tabs {
					v := sl.tabsOf[p.Of]
					if v.kind == kindFile && v.file.path == "a.go" {
						closePt = port.Point{
							X: sl.tabs.Min.X + p.Close.X + p.Close.W/2,
							Y: (sl.tabs.Min.Y + sl.tabs.Max.Y) / 2,
						}
						found = true
						break
					}
				}
				if !found {
					t.Fatal("premise: could not locate a.go tab close button")
				}
				r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: closePt})
				r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Clicks: 1, Pos: closePt})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newDefRig(t)
			for _, f := range []string{"b.go", "a.go"} {
				if err := r.w.Open(r.h, f, nil); err != nil {
					t.Fatal(err)
				}
				r.settle()
			}
			at := strings.Index(r.text(), "Helper")
			if at < 0 {
				t.Fatal("premise: Helper not found")
			}
			r.w.cur.ed.SelectRange(r.h, at, at)
			r.frame()
			before := r.text()

			// Start an IME composition in a.go (making a.go dirty).
			s, e := h7Compose(r)
			if !r.w.cur.ed.Composing() {
				t.Fatal("premise: a.go is not composing")
			}

			// Open the close modal via the non-Run path.
			tc.openModal(t, r)
			r.frame()
			if !r.w.CloseModalOpen() {
				t.Fatalf("premise: close modal did not open (msg=%q)", r.w.Message())
			}

			// R91: moving keys to the close modal must end the composition as typed.
			if r.w.cur.ed.Composing() {
				t.Errorf("opening close modal via %s left a.go editor stuck in Composing()=true", tc.name)
			}

			// While the modal is up, the platform commits and clears marked range.
			h7Commit(r, s, e, "日本")
			r.settle()
			if got := r.text(); got != before[:at]+"ni"+before[at:] {
				t.Fatalf("late commit while modal open modified file: got %q", got[:min(60, len(got))])
			}

			// Cancel the modal with Escape: focus returns to a.go.
			r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
			r.settle()
			if r.w.CloseModalOpen() {
				t.Fatal("premise: Esc did not cancel close modal")
			}

			// Backspace must now delete the 'i' of "ni", not be swallowed by a stuck composition.
			r.w.Event(r.h, port.Stroke{Key: port.KeyBackspace})
			r.frame()
			want := before[:at] + "n" + before[at:]
			if got := r.text(); got != want {
				t.Fatalf("after cancelling close modal, Backspace was swallowed (ed.Composing()=%v): got %q, want %q",
					r.w.cur.ed.Composing(), got[:min(60, len(got))], want[:min(60, len(want))])
			}
		})
	}
}

// Same R91 + R95 seam when composing inside the comment box over an unsaved
// file and MayClose opens the close modal: cancelling the modal must not leave
// the comment box stuck in Composing()=true with Backspace dead.
func TestZZHuntA1IMECloseModalDuringCommentBoxComposition(t *testing.T) {
	r := newDefRig(t)
	// Make a.go dirty so MayClose opens the close modal.
	ti := r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "// dirty\n")
	r.frame()

	at := strings.Index(r.text(), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at+len("Helper"))
	r.frame()
	r.w.Run(r.h, CmdComment)
	r.frame()
	if r.w.comp == nil {
		t.Fatal("premise: comment box not open")
	}

	// Start IME composition inside the comment box.
	ti = r.w.TextInput()
	ti.ReplaceText(0, 0, "ni")
	ti.SetMarkedRange(0, 2)
	ti.SetSelection(2, 2)
	r.frame()
	if !r.w.comp.ed.Composing() {
		t.Fatal("premise: comment box not composing")
	}

	if r.w.MayClose() {
		t.Fatal("premise: MayClose returned true on dirty file")
	}
	r.frame()
	if !r.w.CloseModalOpen() {
		t.Fatal("premise: close modal not open")
	}

	// Platform commits while modal is up.
	h7Commit(r, 0, 2, "に")
	r.settle()

	// Cancel modal.
	r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
	r.settle()
	if r.w.CloseModalOpen() {
		t.Fatal("premise: Esc did not cancel modal")
	}
	if r.w.comp == nil {
		t.Fatal("premise: comment box disappeared on modal cancel")
	}

	// Backspace inside the comment box must delete 'i', not be swallowed.
	r.w.Event(r.h, port.Stroke{Key: port.KeyBackspace})
	r.frame()
	if got := r.w.comp.ed.Text(); got != "n" {
		t.Fatalf("after cancelling close modal, Backspace in comment box was swallowed (comp.ed.Composing()=%v): text=%q, want %q",
			r.w.comp.ed.Composing(), got, "n")
	}
}
