package ui

// The second round of attacks on promises 1 and 3: what else can happen
// at each step.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func TestSeveralDefinitionsAtEachStep(t *testing.T) {
	entered := func(r *defRig) port.Point { return landFrom[3].at(r) }
	esc := port.Stroke{Key: port.KeyEscape}

	t.Run("esc while pending leaves the entered file", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.press(entered(r), port.ModCmd)
		a := r.ask()
		r.w.Event(r.h, esc)
		a.answer <- several()
		r.settle()
		if r.w.listResults().m.Entered() != "x.go" || strings.Contains(r.w.Message(), "definitions of") {
			t.Fatalf("esc: entered %q, %q", r.w.listResults().m.Entered(), r.w.Message())
		}
	})
	t.Run("back while pending", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.press(entered(r), port.ModCmd)
		a := r.ask()
		key, _ := ParseKey("ctrl-minus")
		r.w.Event(r.h, key)
		a.answer <- several()
		r.settle()
		if r.w.listResults().m.Entered() != "" || strings.Contains(r.w.Message(), "definitions of") || strings.Contains(r.w.MultibufferDump(), "c.go") {
			t.Fatalf("back while pending: %q\n%s", r.w.Message(), r.w.MultibufferDump())
		}
	})
	t.Run("esc after landing keeps them", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.press(entered(r), port.ModCmd)
		r.ask().answer <- several()
		r.settle()
		r.w.Event(r.h, esc)
		r.frame()
		if !strings.Contains(r.w.MultibufferDump(), "c.go") || r.w.target() != paneRight {
			t.Fatal("esc threw the definitions away")
		}
	})
	t.Run("a key before the frame after back", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.press(entered(r), port.ModCmd)
		r.ask().answer <- several()
		r.settle()
		x := r.w.tabs["x.go"].doc.Buf
		c := r.w.tabs["c.go"].doc.Buf
		was, cWas := x.Snapshot().Text().Len(), c.Snapshot().Rev()
		if !r.w.Run(r.h, CmdMbBack) {
			t.Fatal("no back")
		}
		r.w.TextInput().ReplaceText(r.selStart(), r.selStart(), "q") // no frame yet
		r.frame()
		if x.Snapshot().Text().Len() != was+1 || c.Snapshot().Rev() != cWas {
			t.Fatal("typing before the next frame did not go where back put the keys")
		}
	})
	t.Run("the multibuffer closed while pending", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.press(entered(r), port.ModCmd)
		a := r.ask()
		r.w.CloseMultibuffer(r.h)
		r.frame()
		a.answer <- several()
		r.settle()
		// x.go's document may be gone with it: shown, or said, never behind something
		if strings.Contains(r.w.Message(), "definitions of") {
			r.defsShown()
		}
		if n, last := r.w.Panics(); n > 0 {
			t.Fatal(last)
		}
	})
	t.Run("closed at the press", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		p := entered(r)
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCmd, Clicks: 1})
		r.ask().answer <- several()
		r.settle()
		r.w.CloseMultibuffer(r.h)
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		r.frame()
		_ = r.w.Run(r.h, CmdMbBack)
		r.frame()
		if n, last := r.w.Panics(); n > 0 {
			t.Fatal(last)
		}
	})
	t.Run("back with the click's file closed", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		p := entered(r)
		if err := r.w.Open(r.h, "d.go", nil); err != nil {
			t.Fatal(err)
		}
		r.until("d.go", func() bool { r.frame(); return r.w.cur.path == "d.go" })
		r.w.setFocus(r.h, paneRight)
		r.frame()
		r.press(p, port.ModCmd)
		r.ask().answer <- several()
		r.settle()
		r.w.show(r.w.tabs["a.go"])
		if err := r.w.CloseFile(r.h, "d.go"); err != nil {
			t.Fatal(err)
		}
		if !r.w.navStep(r.h, false) || r.w.listResults().m.Entered() != "x.go" || r.w.target() != paneRight {
			t.Fatal("back did not return to the entered file")
		}
	})
	t.Run("a theme and a size changed while it was away", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.press(entered(r), port.ModCmd)
		r.ask().answer <- several()
		r.settle()
		th := r.w.Theme()
		th.Code.Size += 3
		r.w.SetTheme(th)
		r.settle()
		want := r.w.listResults().list.Font.Size
		if !r.w.navStep(r.h, false) {
			t.Fatal("no back")
		}
		r.settle()
		if got := r.w.listResults().list.Font.Size; got != want {
			t.Fatalf("back in another font: %v, want %v", got, want)
		}
	})
	t.Run("a comment box in the definitions, then back", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.press(entered(r), port.ModCmd)
		r.ask().answer <- several()
		r.settle()
		r.mbPoint("func Helper")
		r.w.beginComment(r.h)
		r.frame()
		if r.w.comp == nil {
			t.Fatal("setup: no box")
		}
		if !r.w.navStep(r.h, false) {
			t.Fatal("no back")
		}
		r.settle()
		if r.w.comp != nil && r.w.comp.mbItem != 0 {
			t.Fatal("the definitions' box is in the multibuffer under them")
		}
		if r.w.listResults().m.Entered() != "x.go" {
			t.Fatal("back lost the entered file")
		}
	})
	t.Run("a pending undo does not outlive the view", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.openMb("x.go:1-8", "a.go:1-6")
		p := r.mbPoint("Helper")
		r.press(p, port.ModCmd)
		a := r.ask()
		x := r.w.tabs["x.go"].doc.Buf
		a.answer <- several()
		r.settle()
		rev := x.Snapshot().Rev()
		r.w.Event(r.h, port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd})
		r.frame()
		if x.Snapshot().Rev() != rev {
			t.Fatal("undo in the definitions changed a file they do not show")
		}
	})
	t.Run("unsaved text in a multibuffer that was left is never lost", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		p := entered(r)
		r.w.tabs["x.go"].ed.ReplaceText(0, 0, "// unsaved\n")
		r.frame()
		p = r.mbPoint("Helper")
		r.press(p, port.ModCmd)
		r.ask().answer <- several()
		r.settle()
		r.w.CloseMultibuffer(r.h)
		r.settle()
		x := r.w.tabs["x.go"]
		if x == nil || x.holds == 0 || !x.doc.Modified() { // tabs-a: still shown in the results it was typed in
			t.Fatal("closing let go of unsaved text")
		}
	})
	t.Run("several again from the definitions", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.press(entered(r), port.ModCmd)
		r.ask().answer <- several()
		r.settle()
		tabs := len(r.w.results())
		r.press(r.mbPoint("Helper"), port.ModCmd)
		r.ask().answer <- several()
		r.settle()
		r.defsShown()
		// tabs-a: the same name again refreshes its tab (one tab of that title)
		if len(r.w.results()) != tabs || !r.w.navStep(r.h, false) || r.w.listResults() == nil || r.w.listResults().title != "Helper" {
			t.Fatal("the first definitions are not back")
		}
		r.frame()
		if !r.w.navStep(r.h, false) || r.w.listResults().m.Entered() != "x.go" {
			t.Fatal("the entered file is not back")
		}
	})
}

// selStart is the platform's caret in the pane with the keys.
func (r *defRig) selStart() int {
	a, _ := r.w.TextInput().Selection()
	return a
}
