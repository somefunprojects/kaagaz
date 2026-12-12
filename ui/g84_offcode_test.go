package ui

// R84's added clause, attacked: off code in the code view no key edits at
// the caret; on code, and after a caret key, they do.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// g84OffCode are the presses on what is not code.
func g84OffCode() map[string]func(r *r801Rig) {
	return map[string]func(r *r801Rig){
		"a head":   func(r *r801Rig) { r.press(r.head(), 1) },
		"a file":   func(r *r801Rig) { r.press(r.rowOf(view.HeadFile), 1) },
		"a notice": func(r *r801Rig) { r.press(r.rowOf(view.HeadNotice), 1) },
		"More":     func(r *r801Rig) { r.press(r.control(reviewcomp.ActClaim), 1) },
		"a removed row, and esc": func(r *r801Rig) {
			r.press(r.removed(), 1)
			r.frames()
			r.stroke(port.KeyEscape, 0)
		},
		"the title": func(r *r801Rig) {
			t := r.w.reviewTitleRect()
			r.press(port.Point{X: t.Min.X + 4, Y: (t.Min.Y + t.Max.Y) / 2}, 1)
		},
		"below the text": func(r *r801Rig) {
			t := r.w.reviewRect()
			r.press(port.Point{X: (t.Min.X + t.Max.X) / 2, Y: t.Max.Y - 1}, 1)
		},
	}
}

// g84Texts is every open file's text, for "nothing changed".
func g84Texts(w *Workspace) string {
	var b strings.Builder
	for _, name := range []string{"a.go", "b.txt"} {
		if d := w.DocumentOf(name); d != nil {
			b.WriteString(d.Buf.Snapshot().Text().String())
		}
	}
	return b.String()
}

// g84Edits is every way to change text: both text routes and every binding
// of the text's keymap that is not a caret key, undo's or save.
func g84Edits() map[string]func(r *r801Rig) {
	out := map[string]func(r *r801Rig){
		"typed": func(r *r801Rig) { r.s.driver().Type("z") },
		"committed by the input method": func(r *r801Rig) {
			ti := r.w.TextInput()
			a, b := ti.Selection()
			ti.ReplaceText(min(a, b), max(a, b), "日本")
		},
		"composed": func(r *r801Rig) {
			ti := r.w.TextInput()
			a, _ := ti.Selection()
			ti.ReplaceText(a, a, "ni")
			ti.SetMarkedRange(a, a+2)
		},
		"pasted": func(r *r801Rig) { r.w.Event(r.s.h, port.PasteEvent{Text: "pasted"}) },
		"enter":  func(r *r801Rig) { r.stroke(port.KeyEnter, 0) },
		"tab":    func(r *r801Rig) { r.stroke(port.KeyTab, 0) },
	}
	for _, b := range view.MacKeymap.Bindings {
		c := b.Command
		if strings.HasPrefix(c, "file.") || strings.HasPrefix(c, "caret.") || strings.HasPrefix(c, "select.") || c == "edit.undo" || c == "edit.redo" || strings.Contains(b.Keys, " ") {
			continue
		}
		if s, ok := ParseKey(b.Keys); ok {
			out["key "+b.Keys+" "+c] = func(r *r801Rig) { r.w.Event(r.s.h, s) }
		}
	}
	return out
}

func TestG84OffCodeNothingEdits(t *testing.T) {
	presses, edits := g84OffCode(), g84Edits()
	if testing.Short() {
		for name := range presses {
			if name != "a head" && name != "More" {
				delete(presses, name)
			}
		}
	}
	for on, press := range presses {
		for how, edit := range edits {
			t.Run(on+"/"+how, func(t *testing.T) {
				r := newR801(t)
				press(r)
				r.frames()
				before := g84Texts(r.w)
				edit(r)
				r.frames()
				if got := g84Texts(r.w); got != before {
					t.Fatalf("edited: %q, was %q (%q)", got, before, r.w.Message())
				}
			})
		}
	}
}

func TestG84OffCodeSaysWhatToDo(t *testing.T) {
	for on, press := range g84OffCode() {
		t.Run(on, func(t *testing.T) {
			r := newR801(t)
			press(r)
			r.frames()
			r.s.driver().Type("z")
			if want := "Click a code line first"; r.w.Message() != want {
				t.Errorf("typing said %q, want %q", r.w.Message(), want)
			}
			r.w.Run(r.s.h, CmdItemToFile)
			if want := pressCodeFirst; r.w.Message() != want {
				t.Errorf("item-to-file said %q, want %q", r.w.Message(), want)
			}
			// focus out and back ends nothing
			r.w.Event(r.s.h, port.FocusEvent{Focused: false})
			r.w.Event(r.s.h, port.FocusEvent{Focused: true})
			r.frames()
			before := g84Texts(r.w)
			r.s.driver().Type("z")
			if g84Texts(r.w) != before {
				t.Error("focus out and back ended it")
			}
		})
	}
}

func TestG84OffCodeEnds(t *testing.T) {
	for name, end := range map[string]func(r *r801Rig){
		"a press on code": func(r *r801Rig) { r.press(r.code, 1) },
		"left":            func(r *r801Rig) { r.stroke(port.KeyLeft, 0) },
		"right":           func(r *r801Rig) { r.stroke(port.KeyRight, 0) },
		"down":            func(r *r801Rig) { r.stroke(port.KeyDown, 0) },
		"the line's end":  func(r *r801Rig) { r.stroke(port.KeyRight, port.ModCmd) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newR801(t)
			r.press(r.head(), 1)
			r.frames()
			end(r)
			r.frames()
			before := g84Texts(r.w)
			r.s.driver().Type("z")
			if g84Texts(r.w) == before {
				t.Fatalf("still held: %q", r.w.Message())
			}
		})
	}
}

// What must work while it holds.
func TestG84OffCodeLeavesAlone(t *testing.T) {
	t.Run("save and undo", func(t *testing.T) {
		r := newR801(t)
		r.s.driver().Type("z")
		r.frames()
		r.press(r.head(), 1)
		r.frames()
		r.s.driver().Chord('S', 0)
		r.s.settle()
		data, err := os.ReadFile(filepath.Join(r.root, "a.go"))
		if err != nil || !strings.Contains(string(data), "z") {
			t.Fatalf("cmd-S saved nothing: %q %v", r.w.Message(), err)
		}
		edited := g84Texts(r.w)
		for i := 0; i < 2 && g84Texts(r.w) == edited; i++ { // R60b: the first may go there
			r.s.driver().Chord('Z', 0)
			r.frames()
		}
		if g84Texts(r.w) == edited {
			t.Fatalf("cmd-Z did nothing: %q", r.w.Message())
		}
	})
	t.Run("copy keeps the selection", func(t *testing.T) {
		r := newR801(t)
		r.stroke(port.KeyRight, port.ModShift)
		r.frames()
		r.press(r.head(), 1)
		r.frames()
		r.s.driver().Chord('C', 0)
		if r.s.h.clip == "" {
			t.Fatal("cmd-C copied nothing")
		}
	})
	t.Run("a box is never held", func(t *testing.T) {
		r := newR801(t)
		r.press(r.removed(), 1)
		r.frames()
		r.s.driver().Type("in the box")
		if r.w.comp == nil || r.w.comp.ed.Text() != "in the box" {
			t.Fatalf("the box was held: %q", r.w.Message())
		}
	})
	t.Run("a multibuffer types on", func(t *testing.T) {
		r := newR801(t)
		r.multibuffer()
		r.frames()
		r.press(r.mbHead(), 1)
		r.frames()
		if r.w.listResults().list.Refused {
			t.Fatal("the rule reached the multibuffer")
		}
	})
}

// A composition open at the press does not keep the caret keys from ending it.
func TestG84OffCodeEndsWithACompositionOpen(t *testing.T) {
	r := newR801(t)
	ti := r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "k")
	ti.SetMarkedRange(a, a+1)
	r.frames()
	r.press(r.head(), 1)
	r.frames()
	ti.ReplaceText(a, a+1, "世") // the commit: held
	ti.SetMarkedRange(-1, -1)   // and the platform closes it
	r.stroke(port.KeyRight, 0)
	r.frames()
	before := g84Texts(r.w)
	r.s.driver().Type("z")
	if g84Texts(r.w) == before {
		t.Fatalf("still held after a caret key: %q", r.w.Message())
	}
}
