package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// R78 4: the three keys, standalone only, and what they leave alone.

func sizedWorkspace(t *testing.T, size float32, edit func(*Config)) (*Workspace, *sizeRig) {
	t.Helper()
	var b strings.Builder
	b.WriteString("package a\n\n")
	for range 200 {
		b.WriteString("func naïve() { _ = \"中文 🙂\" } // a line\n")
	}
	w, _, _ := newMemWorkspace(t, map[string]string{"a.go": b.String(), "b.go": b.String()}, "a.go", func(c *Config) {
		c.Font = port.FontSpec{Family: "Go Mono", Weight: 400, Size: size}
		if edit != nil {
			edit(c)
		}
	})
	r := newSizeRig(t, w)
	r.scale = 1 // the rig's own surface
	r.settle()
	return w, r
}

func (r *sizeRig) wantSize(what string, size float32) {
	r.t.Helper()
	r.frame()
	if got := r.w.Theme().Code.Size; got != size || r.w.FileEditor().Font.Size != size || r.w.Theme().UI(view.StepUI, 400).Size != size {
		r.t.Fatalf("%s: code %v, the file %v, the interface %v; want %v", what, got, r.w.FileEditor().Font.Size, r.w.Theme().UI(view.StepUI, 400).Size, size)
	}
}

func TestSizeKeysStepHoldAtTheBoundsAndRestore(t *testing.T) {
	for _, c := range []struct{ start, up, down float32 }{
		{14, 15, 13}, {10, 11, 10}, {32, 32, 31}, {17.5, 18.5, 16.5}, {9, 10, 9}, {6, 10, 6}, {40, 40, 32}, {31.5, 32, 30.5},
	} {
		w, r := sizedWorkspace(t, c.start, nil)
		d := r.driver()
		r.wantSize("start", c.start)
		d.Chord('=', 0)
		r.wantSize("cmd-=", c.up)
		d.Chord('0', 0)
		r.wantSize("cmd-0", c.start)
		d.Chord('-', 0)
		r.wantSize("cmd--", c.down)
		for range 40 { // held, with no frame between
			d.Chord('=', 0)
		}
		r.wantSize("cmd-= held", 32)
		d.Chord('=', 0)
		r.wantSize("cmd-= at the bound", 32)
		for range 40 {
			d.Chord('-', 0)
			r.frame()
		}
		r.wantSize("cmd-- held", 10)
		d.Chord('0', 0)
		r.wantSize("cmd-0 from the bound", c.start)
		if w.Document().Modified() {
			t.Fatal("a size key typed")
		}
	}
}

func TestNoSizeIsTheDefaults(t *testing.T) {
	_, r := sizedWorkspace(t, 0, nil)
	r.wantSize("no size", 13)
	r.driver().Chord('=', 0)
	r.driver().Chord('=', 0)
	r.wantSize("two steps", 15)
	r.driver().Chord('0', 0)
	r.wantSize("cmd-0", 13)
}

func TestSizeKeysLeaveOtherKeysAlone(t *testing.T) {
	w, r := sizedWorkspace(t, 14, nil)
	d := r.driver()
	before := w.Text()
	d.Type("=-0")
	if w.Text() != "=-0"+before {
		t.Fatal("typing = - 0 did not type")
	}
	r.wantSize("typing", 14)
	for _, r0 := range []rune("=-0") {
		for _, m := range []port.Mods{port.ModAlt, port.ModCtrl, port.ModShift, port.ModAlt | port.ModShift} {
			d.Chord(r0, m)
			r.wantSize(KeyString(port.Stroke{Key: port.KeyRune, Rune: r0, Mods: m | port.ModCmd}), 14)
		}
	}
	d.Chord('R', port.ModAlt)
	if w.Focus() != "review" {
		t.Fatal("cmd-2 is gone")
	}
	d.Chord('\\', port.ModAlt)
	if w.Focus() != "file" {
		t.Fatal("cmd-1 is gone")
	}
	r.wantSize("cmd-1 and cmd-2", 14)
	for spec, want := range map[string]rune{"cmd-=": '=', "cmd--": '-', "cmd-minus": '-', "cmd-0": '0'} {
		s, ok := ParseKey(spec)
		if !ok || s.Rune != want || s.Mods != port.ModCmd {
			t.Fatalf("%s parses as %+v", spec, s)
		}
		if id := StandaloneKeymap().Command(s); id != "" {
			t.Fatalf("%s is also %s", spec, id)
		}
		if what, ok := TextKey(s); ok {
			t.Fatalf("%s is also the text view's %s", spec, what)
		}
	}
}

func TestInAHostTheSizeKeysDoNothingHere(t *testing.T) {
	keys := PresetKeymap(PresetVSCode)
	w, r := sizedWorkspace(t, 14, func(c *Config) { c.Keys = &keys })
	for _, capture := range []bool{false, true} {
		w.SetCapture(capture)
		for _, k := range []rune("=-0") {
			s := port.Stroke{Key: port.KeyRune, Rune: k, Mods: port.ModCmd}
			if w.key(r.h, s) {
				t.Fatalf("capture %v: the workspace took %s from the host", capture, KeyString(s))
			}
			r.driver().Chord(k, 0)
			r.wantSize("in a host", 14)
		}
	}
}

func TestAZoomAndAThemeDoNotUndoEachOther(t *testing.T) {
	for _, framed := range []bool{true, false} {
		for _, kind := range []string{"fresh", "of the theme in use"} {
			w, r := sizedWorkspace(t, 14, nil)
			d := r.driver()
			d.Chord('=', 0)
			d.Chord('=', 0)
			if framed {
				r.frame()
			}
			th := view.Theme{}
			if kind != "fresh" {
				th = w.Theme()
			}
			th.Canvas = 0x101010FF
			w.SetTheme(th)
			r.wantSize(kind+": the theme after a zoom", 16)
			d.Chord('=', 0)
			r.wantSize(kind+": the zoom after a theme", 17)
			got := w.Theme()
			if got.Canvas != 0x101010FF || w.FileEditor().Theme.Canvas != 0x101010FF {
				t.Fatalf("%s: the zoom lost the theme's colours", kind)
			}
			if got.Code.Family != "Go Mono" {
				t.Fatalf("%s: the zoom lost the face: %+v", kind, got.Code)
			}
		}
	}
	w, r := sizedWorkspace(t, 14, nil)
	th := view.Theme{Code: port.FontSpec{Family: "Their Mono", Weight: 500}, Interface: port.FontSpec{Family: "Their Sans"}, Light: true}
	w.SetTheme(th)
	r.driver().Chord('-', 0)
	r.wantSize("a theme's faces", 13)
	if got := w.Theme(); got.Code.Family != "Their Mono" || got.Code.Weight != 500 || got.Interface.Family != "Their Sans" || !got.Light {
		t.Fatalf("the zoom lost the faces: %+v %+v", got.Code, got.Interface)
	}
}

func TestAHostsSizesRule(t *testing.T) {
	keys := PresetKeymap(PresetVSCode)
	w, r := sizedWorkspace(t, 14, func(c *Config) { c.Keys = &keys })
	r.wantSize("the code size alone, at start", 14)
	r.checkSizes("a host's start", 14)
	l := view.DefaultTheme(true)
	l.Code.Size = 19
	w.SetTheme(l)
	r.wantSize("the code size alone, over the default look", 19)
	r.checkSizes("a host's live change", 19)
	for _, c := range [][2]float32{{18, 13}, {13, 13}, {12, 20}, {22, 22}} {
		l := view.DefaultTheme(false)
		l.Code.Size, l.Interface.Size = c[0], c[1]
		w.SetTheme(l)
		r.frame()
		if got := w.Theme(); got.Code.Size != c[0] || got.UI(view.StepUI, 400).Size != c[1] || !near(w.uiFont.Size, c[1]*12/13) {
			t.Fatalf("both given %v: code %v, interface %v", c, got.Code.Size, got.UI(view.StepUI, 400).Size)
		}
		again := w.Theme() // a live change of the code alone keeps the interface given
		again.Code.Size = 27
		w.SetTheme(again)
		r.frame()
		if got := w.Theme().UI(view.StepUI, 400).Size; got != c[1] {
			t.Fatalf("interface given %v, then the code alone: %v", c[1], got)
		}
	}
	w.SetTheme(view.Theme{Canvas: 0x101010FF})
	r.wantSize("colours alone take the host's size", 14)
}

func TestASizeAfterCloseDoesNothing(t *testing.T) {
	w, r := sizedWorkspace(t, 14, nil)
	r.driver().Chord('=', 0)
	w.Close()
	r.driver().Chord('=', 0)
	r.frame()
	if w.codeSize != 15 {
		t.Fatalf("a key after Close changed the size to %v", w.codeSize)
	}
}
