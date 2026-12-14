package ui

import (
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The close prompt takes every input, and an input on it changes nothing
// behind it (front, 2026-12-13: R95 over R72 under the prompt): the walk's
// highlight and its waiting landing, the undo highlight, the touch and key
// counts, a pending lookup, the cmd-hover underline. A walk's landing waits
// out the prompt: it lands after Cancel and is dropped by any other answer.

const ptaWait, ptaLanded = "1/1 base:notes.txt:30-32 · loading…", "1/1 base:notes.txt:30-32"

// ptaWalkWaiting is a walk's step waiting on notes.txt's held base read,
// with the close prompt up over it (other.txt left unsaved, as a person's
// typing leaves it: the prompt asks).
func ptaWalkWaiting(t *testing.T) (*orderRig, func()) {
	t.Helper()
	r := newGitOrderRig(t)
	if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
		t.Fatal(err)
	}
	started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
	t.Cleanup(release)
	r.w.Run(r.s.h, CmdCallNext)
	<-started
	r.w.FileEditor().TextInput().ReplaceText(0, 0, "unsaved\n") // the editor's own: no key counted
	r.w.OpenCloseModal(r.s.h, CloseQuit, nil, nil)
	r.s.frame()
	if !r.w.CloseModalOpen() || r.w.rv.code.landAfter == nil || r.w.Message() != ptaWait {
		t.Fatalf("premise: prompt %v, waiting %v, %q", r.w.CloseModalOpen(), r.w.rv.code.landAfter != nil, r.w.Message())
	}
	return r, release
}

// ptaState is what an input on the prompt must leave as it was.
type ptaState struct {
	waiting       bool
	msg           string
	here          *stopMark
	undo          view.UndoSlot
	touches, keys uint64
	hover         defHover
	gitPressed    bool
	promptUp      bool
}

func ptaNow(w *Workspace) ptaState {
	return ptaState{
		waiting: w.rv.code.landAfter != nil, msg: w.Message(), here: w.rv.here, undo: w.undo,
		touches: w.touches, keys: w.keys, hover: w.defHover, gitPressed: w.rv.git.pressed,
		promptUp: w.modal != nil,
	}
}

// ptaKinds are the kinds of input a person can give the prompt that it
// takes and that do not answer it.
var ptaKinds = []string{"press", "drag and release", "wheel", "key", "chord", "paste", "typed text", "input method"}

// ptaSend gives w one input of kind k, in the review pane.
func ptaSend(w *Workspace, h port.Host, k string) {
	in := w.reviewRect()
	p := port.Point{X: in.Min.X + 40, Y: in.Min.Y + 40}
	q := port.Point{X: p.X + 30, Y: p.Y + 30}
	switch k {
	case "press":
		w.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonPrimary})
	case "drag and release":
		w.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonPrimary})
		w.Event(h, port.PointerEvent{Kind: port.PointerDrag, Pos: q, Button: port.ButtonPrimary})
		w.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: q, Button: port.ButtonPrimary})
	case "wheel":
		w.Event(h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 40}})
	case "key":
		w.Event(h, port.Stroke{Key: port.KeyDown})
	case "chord":
		w.Event(h, port.Stroke{Key: port.KeyRune, Rune: 'z', Mods: port.ModCmd})
	case "paste":
		w.Event(h, port.PasteEvent{Text: "x"})
	case "typed text":
		w.TextInput().ReplaceText(0, 0, "x")
	case "input method":
		ti := w.TextInput()
		ti.SetMarkedRange(0, 1)
		ti.SetSelection(1, 1)
		ti.ReplaceText(0, 1, "日")
	default:
		panic(k)
	}
}

// What stands behind the prompt: a walk's waiting landing, a walk's landed
// highlight, an undo's highlight.
var ptaBehind = map[string]func(t *testing.T) *orderRig{
	"walk waiting": func(t *testing.T) *orderRig { r, _ := ptaWalkWaiting(t); return r },
	"walk highlight": func(t *testing.T) *orderRig {
		r := newGitOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		r.step(CmdCallNext)
		r.s.until("the step landed", func() bool { return !r.w.Busy() && r.w.rv.code.landAfter == nil })
		if r.w.rv.here == nil {
			t.Fatalf("premise: no walk highlight, %q", r.w.Message())
		}
		r.w.FileEditor().TextInput().ReplaceText(0, 0, "unsaved\n")
		r.w.OpenCloseModal(r.s.h, CloseQuit, nil, nil)
		r.s.frame()
		if r.w.rv.here == nil || !r.w.CloseModalOpen() {
			t.Fatal("premise: the prompt's opening dropped the highlight, or no prompt")
		}
		return r
	},
	// the prompt's opening drops an undo's highlight (OpenCloseModal), so
	// the undo is made in the editor's own calls with the prompt up: what an
	// input on the prompt would then drop
	"undo highlight": func(t *testing.T) *orderRig {
		r := newGitOrderRig(t)
		ed := r.w.FileEditor()
		ptaPromptOver(t, r.w, r.s.h, ed.Doc)
		r.s.frame()
		ed.TextInput().ReplaceText(0, 0, "typed\n")
		if _, err := ed.Exec(r.s.h, "edit.undo", view.Args{}); err != nil {
			t.Fatal(err)
		}
		r.s.frame()
		if !ptaUndoShown(r.w) || !r.w.CloseModalOpen() {
			t.Fatal("premise: no undo highlight, or no prompt")
		}
		return r
	},
}

// ptaUndoShown reports whether an undo's highlight is shown (the slot names
// the editor that shows it).
func ptaUndoShown(w *Workspace) bool { return !reflect.ValueOf(w.undo).FieldByName("ed").IsNil() }

// Every kind of input on the prompt leaves what is behind it, and the
// touch and key counts, as they were.
func TestPromptTakesAllEachInputChangesNothingBehind(t *testing.T) {
	for what, mk := range ptaBehind {
		for _, k := range ptaKinds {
			t.Run(what+"/"+k, func(t *testing.T) {
				r := mk(t)
				before := ptaNow(r.w)
				ptaSend(r.w, r.s.h, k)
				if after := ptaNow(r.w); after != before {
					t.Fatalf("%s on the close prompt changed what is behind it:\n before %+v\n after  %+v", k, before, after)
				}
				r.s.frame()
				if after := ptaNow(r.w); after != before {
					t.Fatalf("%s on the close prompt changed what is behind it by the next frame:\n before %+v\n after  %+v", k, before, after)
				}
			})
		}
	}
}

// The three answers' events: an ignored key, an esc and a click on Cancel
// leave the waiting landing; after Cancel it lands once the read is let go.
func TestPromptTakesAllWalkWaitSurvivesThePrompt(t *testing.T) {
	cancel := map[string]func(r *orderRig){
		"esc_cancel": func(r *orderRig) { r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape}) },
		"click_cancel": func(r *orderRig) {
			b := r.w.modal.btn[2]
			r.s.click(port.Point{X: (b.Min.X + b.Max.X) / 2, Y: (b.Min.Y + b.Max.Y) / 2}, 1)
		},
	}
	for name, do := range cancel {
		t.Run(name, func(t *testing.T) {
			r, release := ptaWalkWaiting(t)
			do(r)
			if r.w.CloseModalOpen() {
				t.Fatal("premise: the prompt is still up")
			}
			if r.w.rv.code.landAfter == nil || r.w.Message() != ptaWait {
				t.Fatalf("the answering event cancelled the walk's wait behind the prompt: waiting %v, %q", r.w.rv.code.landAfter != nil, r.w.Message())
			}
			release()
			r.s.until("the step landed", func() bool { return !r.w.Busy() && r.w.rv.code.landAfter == nil })
			r.frames()
			if r.w.rv.here == nil || r.w.Message() != ptaLanded {
				t.Fatalf("after Cancel the step did not land: here %v, %q", r.w.rv.here != nil, r.w.Message())
			}
		})
	}
	t.Run("ignored_key_while_prompt_up", func(t *testing.T) {
		r, _ := ptaWalkWaiting(t)
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyDown})
		if !r.w.CloseModalOpen() {
			t.Fatal("premise: a down arrow answered the prompt")
		}
		if r.w.rv.code.landAfter == nil || r.w.Message() != ptaWait {
			t.Fatalf("an ignored key on the prompt cancelled the walk's wait: waiting %v, %q", r.w.rv.code.landAfter != nil, r.w.Message())
		}
	})
}

// The read arrives while the prompt is up (after a wheel on it): the step
// does not land behind the prompt, asks no frame while it waits, and lands
// at Cancel.
func TestPromptTakesAllLandingWaitsOutThePrompt(t *testing.T) {
	r, release := ptaWalkWaiting(t)
	ptaSend(r.w, r.s.h, "wheel")
	release()
	r.s.until("the read landed", func() bool { return !r.w.Busy() && !r.w.codeBuilding() })
	r.frames()
	if !r.w.CloseModalOpen() {
		t.Fatal("premise: the prompt went")
	}
	if r.w.rv.here != nil || r.w.rv.code.landAfter == nil || r.w.Message() != ptaWait {
		t.Fatalf("the step landed behind the open prompt: here %v, waiting %v, %q", r.w.rv.here != nil, r.w.rv.code.landAfter != nil, r.w.Message())
	}
	var wakes atomic.Int32
	r.w.SetWake(func() { wakes.Add(1) })
	for range 5 {
		r.s.frame()
	}
	if n := wakes.Load(); n != 0 {
		t.Fatalf("the held landing asked %d frames while the prompt was up", n)
	}
	r.w.TestAnswerCloseModal(ChooseCancel)
	r.s.until("the step landed", func() bool { return r.w.rv.code.landAfter == nil })
	r.frames()
	if r.w.rv.here == nil || r.w.Message() != ptaLanded {
		t.Fatalf("after Cancel the held step did not land: here %v, %q", r.w.rv.here != nil, r.w.Message())
	}
}

// Discard all (or Save all) ends the thing being closed: the held landing
// is dropped with it and never lands.
func TestPromptTakesAllLandingDroppedByDiscardAll(t *testing.T) {
	r, release := ptaWalkWaiting(t)
	r.w.TestAnswerCloseModal(ChooseDiscardAll)
	if r.w.rv.code.landAfter != nil {
		t.Fatal("Discard all left the walk's landing waiting")
	}
	release()
	r.s.until("the read landed", func() bool { return !r.w.Busy() })
	r.frames()
	if r.w.rv.here != nil || r.w.Message() == ptaLanded {
		t.Fatalf("the step landed after Discard all: here %v, %q", r.w.rv.here != nil, r.w.Message())
	}
}

// A host clearing the order under the prompt still cancels the wait (not an
// input on the prompt: as on editor).
func TestPromptTakesAllSetAgentOrderStillCancels(t *testing.T) {
	r, _ := ptaWalkWaiting(t)
	r.w.setAgentOrder(r.s.h, nil, nil)
	if r.w.rv.code.landAfter != nil || strings.HasSuffix(r.w.Message(), " · loading…") {
		t.Fatalf("an order cleared under the prompt left the wait: waiting %v, %q", r.w.rv.code.landAfter != nil, r.w.Message())
	}
}

// With no prompt up a press, a key and typed text still cancel the wait,
// as on editor.
func TestPromptTakesAllNoPromptStillCancels(t *testing.T) {
	for _, in := range []string{"press", "key", "typed text"} {
		t.Run(in, func(t *testing.T) {
			r := newGitOrderRig(t)
			if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
				t.Fatal(err)
			}
			started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
			defer release()
			r.w.Run(r.s.h, CmdCallNext)
			<-started
			if r.w.rv.code.landAfter == nil {
				t.Fatal("premise: waiting")
			}
			ptaSend(r.w, r.s.h, in)
			if r.w.rv.code.landAfter != nil || strings.HasSuffix(r.w.Message(), " · loading…") {
				t.Fatalf("%s with no prompt up left the wait: %q", in, r.w.Message())
			}
		})
	}
}

// ptaPromptOver puts the close prompt up over w naming doc, needing the
// person's answer (as a document that asks makes it).
func ptaPromptOver(t *testing.T, w *Workspace, h port.Host, doc *view.Document) {
	t.Helper()
	w.OpenCloseModal(h, CloseQuit, []*view.Document{doc}, nil)
	if w.modal == nil {
		t.Fatal("premise: no prompt")
	}
	w.modal.needsAnswer = true
}

// A pending lookup is not dropped by a key, a paste or typed text on the
// prompt; answered after Cancel, it lands as it would have.
func TestPromptTakesAllPendingLookupKept(t *testing.T) {
	inputs := map[string]func(r *defRig){
		"key":        func(r *defRig) { r.w.Event(r.h, port.Stroke{Key: port.KeyRight}) },
		"paste":      func(r *defRig) { r.w.Event(r.h, port.PasteEvent{Text: "x"}) },
		"typed text": func(r *defRig) { r.w.TextInput().ReplaceText(0, 0, "x") },
	}
	for name, do := range inputs {
		for _, p := range defPhases {
			t.Run(name+"/"+p.name, func(t *testing.T) {
				r := newDefRig(t)
				finish := p.start(r)
				ptaPromptOver(t, r.w, r.h, r.w.cur.doc)
				r.frame()
				keys := r.w.keys
				do(r)
				r.frame()
				if r.w.keys != keys || strings.Contains(r.w.Message(), "discarded") {
					t.Fatalf("%s on the prompt dropped the pending lookup: keys %d→%d, %q", name, keys, r.w.keys, r.w.Message())
				}
				r.w.TestAnswerCloseModal(ChooseCancel)
				finish()
				r.settle()
				r.wantAt("b.go", "Helper")
			})
		}
	}
}

// No cmd-hover underline is set over the code behind the prompt.
func TestPromptTakesAllNoCmdHoverBehind(t *testing.T) {
	r := newDefRig(t)
	at := r.point("Helper")
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: at, Mods: port.ModCmd})
	r.frame()
	if r.w.defHover.ed == nil {
		t.Fatal("premise: no cmd-hover with no prompt")
	}
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: at})
	r.frame()
	if r.w.defHover.ed != nil {
		t.Fatal("premise: cmd-hover stayed with cmd let go")
	}
	ptaPromptOver(t, r.w, r.h, r.w.cur.doc)
	r.frame()
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: at, Mods: port.ModCmd})
	if r.w.defHover.ed != nil {
		t.Fatal("a cmd-move on the prompt set the cmd-hover underline behind it")
	}
	r.frame()
	if r.w.defHover.ed != nil {
		t.Fatal("a frame with cmd held set the cmd-hover underline behind the prompt")
	}
}

// The held key that answered the prompt is the prompt's until let go: its
// repeats change nothing behind (Save all by cmd-S or enter, held past the
// answer); a key pressed after its release counts as before.
func TestPromptTakesAllHeldAnswerRepeat(t *testing.T) {
	for name, key := range map[string]port.Stroke{
		"cmd-S": {Key: port.KeyRune, Rune: 's', Mods: port.ModCmd},
		"enter": {Key: port.KeyEnter},
	} {
		t.Run(name, func(t *testing.T) {
			r := newDefRig(t)
			finish := defPhases[0].start(r)
			ptaPromptOver(t, r.w, r.h, r.w.cur.doc)
			r.frame()
			keys, touches := r.w.keys, r.w.touches
			r.w.Event(r.h, key)
			r.until("Save all ended the prompt", func() bool { r.frame(); return !r.w.CloseModalOpen() })
			for range 3 {
				r.w.Event(r.h, key) // the key's repeats, not let go
			}
			if r.w.keys != keys || r.w.touches != touches || strings.Contains(r.w.Message(), "discarded") {
				t.Fatalf("%s held past Save all changed what is behind: keys %d→%d, touches %d→%d, %q", name, keys, r.w.keys, touches, r.w.touches, r.w.Message())
			}
			r.w.Event(r.h, port.KeyRelease{Key: key.Key, Rune: key.Rune})
			finish()
			r.settle()
			r.wantAt("b.go", "Helper")
		})
	}
	t.Run("new key after the release", func(t *testing.T) {
		r, _ := ptaWalkWaiting(t)
		keys := r.w.keys
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		r.w.Event(r.s.h, port.KeyRelease{Key: port.KeyEscape})
		if r.w.rv.code.landAfter == nil || r.w.keys != keys {
			t.Fatal("premise: Esc and its release changed what is behind")
		}
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.keys != keys+1 || r.w.rv.code.landAfter != nil {
			t.Fatalf("a new key after the release did not count: keys %d→%d, waiting %v", keys, r.w.keys, r.w.rv.code.landAfter != nil)
		}
	})
}
