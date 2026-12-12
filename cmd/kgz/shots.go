//go:build darwin || cgo

package main

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

const shotW, shotH, shotScale = 1100, 800, 2

// shooter drives one editor through an offscreen surface and writes a
// numbered PNG after each step of the scenario.
type shooter struct {
	o    *giosurface.Offscreen
	dir  string
	n    *int
	last *image.RGBA
}

func newShooter(dir string, n *int, text string, font port.FontSpec, sys bool) (*shooter, *view.Editor, error) {
	return newShooterDoc(dir, n, view.NewDocument(text, buffer.Options{}), font, sys)
}

func newShooterDoc(dir string, n *int, doc *view.Document, font port.FontSpec, sys bool) (*shooter, *view.Editor, error) {
	ed := view.NewEditor(doc, font)
	o, err := giosurface.NewOffscreen(ed, giosurface.OffscreenOptions{Width: shotW, Height: shotH, Scale: shotScale, SystemFonts: sys})
	if err != nil {
		return nil, nil, err
	}
	return &shooter{o: o, dir: dir, n: n}, ed, nil
}

func (s *shooter) shot(name string) (*image.RGBA, error) {
	s.o.Frame(time.Now())
	img, _, err := s.o.Render()
	if err != nil {
		return nil, err
	}
	*s.n++
	p := filepath.Join(s.dir, fmt.Sprintf("%02d-%s.png", *s.n, name))
	f, err := os.Create(p)
	if err != nil {
		return nil, err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return nil, err
	}
	fmt.Println(p)
	s.last = img
	return img, f.Close()
}

func key(k port.Key, m port.Mods) port.Event { return port.KeyEvent{Key: k, Mods: m} }

func (s *shooter) keys(k port.Key, m port.Mods, n int) {
	for range n {
		s.o.Send(key(k, m))
	}
}

// textDiff counts differing pixels in the text area, right of the gutter
// and above the status strip: the part that must not move when an agent
// edits above the viewport. Differences of one or two levels in a channel
// are rasteriser rounding (the same glyphs at another document y) and are
// counted separately as noise.
func textDiff(a, b *image.RGBA) (n, noise int) {
	if a.Rect != b.Rect {
		return -1, 0
	}
	absd := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	for y := 0; y < a.Rect.Dy()-30*shotScale; y++ {
		for x := 100 * shotScale; x < a.Rect.Dx(); x++ {
			i := a.PixOffset(x, y)
			switch d := max(absd(a.Pix[i], b.Pix[i]), absd(a.Pix[i+1], b.Pix[i+1]), absd(a.Pix[i+2], b.Pix[i+2])); {
			case d > 2:
				n++
			case d > 0:
				noise++
			}
		}
	}
	return n, noise
}

// runShots renders the scripted scenario for text into dir.
func runShots(dir, text string, font port.FontSpec, sys bool) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(dir, "[0-9][0-9]-*.png"))
	for _, p := range old {
		os.Remove(p)
	}
	n := 0
	s, _, err := newShooter(dir, &n, text, font, sys)
	if err != nil {
		return err
	}
	defer s.o.Release()
	lineH := float32(int(font.Size*1.5 + 0.5))
	step := func(name string, do func()) error {
		if do != nil {
			do()
		}
		_, err := s.shot(name)
		return err
	}
	steps := []struct {
		name string
		do   func()
	}{
		{"first-frame", nil},
		{"typed-line", func() {
			s.o.Type(`s := "naïve café"`)
			s.o.Send(key(port.KeyTab, 0))
			s.o.Type("// 日本語 中文 😀 é ñ Ω→λ")
			s.o.Send(key(port.KeyTab, 0))
			s.o.Type("|")
			s.o.Send(key(port.KeyEnter, 0))
			s.o.Type("\tab\tabcd\tabcdefg\t|")
			s.o.Send(key(port.KeyEnter, 0))
			s.o.Type("日本\t|\t中文字\t|")
			s.keys(port.KeyUp, 0, 2)
			s.keys(port.KeyEnd, 0, 1)
			s.keys(port.KeyLeft, 0, 9) // caret between the CJK and the emoji
		}},
		{"caret-line-end", func() {
			s.keys(port.KeyDown, 0, 8)
			s.keys(port.KeyEnd, 0, 1)
		}},
		{"caret-line-start", func() { s.keys(port.KeyHome, 0, 1) }},
		{"caret-mid-word", func() { s.keys(port.KeyRight, 0, 7) }},
		{"select-shift-arrows", func() {
			s.keys(port.KeyDown, port.ModShift, 3)
			s.keys(port.KeyRight, port.ModShift, 5)
		}},
		{"select-shift-up", func() {
			s.keys(port.KeyRight, 0, 1)
			s.keys(port.KeyDown, 0, 6)
			s.keys(port.KeyEnd, 0, 1)
			s.keys(port.KeyUp, port.ModShift, 4)
			s.keys(port.KeyLeft, port.ModShift, 3)
		}},
		{"select-pointer-drag", func() {
			s.o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 300, Y: 205}, Clicks: 1})
			for i := 1; i <= 10; i++ {
				f := float32(i) / 10
				s.o.Send(port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: 300 + 260*f, Y: 205 + 190*f}})
			}
			s.o.Send(port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 560, Y: 395}})
		}},
		{"select-over-typed-line", func() {
			s.o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 120, Y: 10}, Clicks: 1})
			s.o.Send(port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: 420, Y: 3*lineH + 10}})
			s.o.Send(port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 420, Y: 3*lineH + 10}})
		}},
		{"scroll-middle", func() {
			s.o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 300, Y: 205}, Clicks: 1})
			s.o.Send(port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 300, Y: 205}})
			s.o.Send(port.ScrollEvent{Delta: port.Point{Y: 600*lineH + 7}})
		}},
		{"scroll-end", func() { s.o.Send(port.ScrollEvent{Delta: port.Point{Y: 1e7}}) }},
		{"page-up-from-end", func() {
			s.keys(port.KeyDown, port.ModCmd, 1)
			s.keys(port.KeyPageUp, 0, 2)
		}},
	}
	for _, st := range steps {
		if err := step(st.name, st.do); err != nil {
			return err
		}
	}

	// agent insert above the viewport, anchoring on then off
	s.o.Send(port.ScrollEvent{Delta: port.Point{Y: -1e7}}, port.ScrollEvent{Delta: port.Point{Y: 500*lineH + 9}})
	for _, mode := range []string{"anchor-on", "anchor-off"} {
		before, err := s.shot("agent-" + mode + "-before")
		if err != nil {
			return err
		}
		s.o.Send(key(port.KeyF2, 0))
		after, err := s.shot("agent-" + mode + "-after")
		if err != nil {
			return err
		}
		moved, noise := textDiff(before, after)
		fmt.Printf("   F2 with %s: %d text-area pixels changed (plus %d within rounding noise)\n", mode, moved, noise)
		s.o.Send(key(port.KeyF3, 0))
	}

	// a very long line
	long := strings.Repeat("the quick brown fox jumps over the lazy dog 0123456789 ", 60)
	if err := step("long-line-caret-at-end", func() {
		s.keys(port.KeyUp, port.ModCmd, 1)
		s.keys(port.KeyDown, 0, 3)
		s.keys(port.KeyEnter, 0, 1)
		s.o.Type("x := \"" + long + "\" // end")
	}); err != nil {
		return err
	}
	if err := step("long-line-home", func() { s.keys(port.KeyHome, 0, 1) }); err != nil {
		return err
	}
	if err := step("long-line-scrolled-x", func() { s.o.Send(port.ScrollEvent{Delta: port.Point{X: 2000}}) }); err != nil {
		return err
	}

	// narrower window, same editor state
	if err := s.o.Resize(520, shotH); err != nil {
		return err
	}
	if err := step("resized-narrow-long-line", nil); err != nil {
		return err
	}
	if err := step("resized-narrow-code", func() {
		s.o.Send(port.ScrollEvent{Delta: port.Point{X: -1e7, Y: 300 * lineH}})
	}); err != nil {
		return err
	}

	// an empty file
	e, _, err := newShooter(dir, &n, "", font, sys)
	if err != nil {
		return err
	}
	defer e.o.Release()
	if _, err := e.shot("empty-file"); err != nil {
		return err
	}
	e.o.Type("a")
	if _, err = e.shot("empty-file-typed"); err != nil {
		return err
	}
	if err := runEditingShots(dir, &n, text, font, sys); err != nil {
		return err
	}
	return runWrapShots(dir, &n, text, font, sys)
}

// runEditingShots shows what the engine adds to the prototype: several
// cursors, word and line selection, indentation, undo by actor, saving.
func runEditingShots(dir string, n *int, text string, font port.FontSpec, sys bool) error {
	lineH := float32(int(font.Size*1.5 + 0.5))
	cmd := func(r rune, m port.Mods) port.Event {
		return port.KeyEvent{Key: port.KeyRune, Rune: r, Mods: m | port.ModCmd}
	}
	click := func(s *shooter, x, y float32, clicks int, m port.Mods) {
		p := port.Point{X: x, Y: y}
		s.o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: clicks, Mods: m}, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	}
	row := func(i int) float32 { return float32(i)*lineH + lineH/2 }

	s, _, err := newShooter(dir, n, text, font, sys)
	if err != nil {
		return err
	}
	defer s.o.Release()
	s.o.Frame(time.Now()) // as a window has drawn itself before the first click
	steps := []struct {
		name string
		do   func()
	}{
		{"multi-cursor-alt-click", func() {
			click(s, 300, row(4), 1, 0)
			for i := 5; i <= 8; i++ {
				click(s, 300, row(i), 1, port.ModAlt)
			}
		}},
		{"multi-cursor-typed", func() { s.o.Type("«here»") }},
		{"multi-cursor-undone", func() { s.o.Send(cmd('Z', 0)) }},
		{"double-click-word", func() { click(s, 190, row(12), 2, 0) }},
		{"add-next-occurrence", func() { s.o.Send(cmd('D', 0), cmd('D', 0), cmd('D', 0)) }},
		{"triple-click-line", func() { click(s, 300, row(14), 3, 0) }},
		{"indent-selection", func() {
			s.keys(port.KeyDown, port.ModShift, 3)
			s.o.Send(key(port.KeyTab, 0), key(port.KeyTab, 0))
		}},
		{"outdent-selection", func() { s.o.Send(key(port.KeyTab, port.ModShift)) }},
		{"agent-edit-with-human-edits", func() {
			s.o.Send(port.ScrollEvent{Delta: port.Point{Y: 30 * lineH}})
			click(s, 300, row(6), 1, 0)
			s.o.Type("// typed by the human before the agent's turn")
			s.o.Send(key(port.KeyF2, 0))
			s.o.Send(port.ScrollEvent{Delta: port.Point{Y: -8 * lineH}})
		}},
		{"human-undo-keeps-agent-text", func() { s.o.Send(cmd('Z', 0)) }},
		{"agent-turn-undone", func() { s.o.Send(key(port.KeyF4, 0)) }},
		{"chord-pending", func() { s.o.Send(cmd('K', 0)) }},
	}
	for _, st := range steps {
		st.do()
		if _, err := s.shot(st.name); err != nil {
			return err
		}
	}

	// saving: a real file in a scratch directory, through the file store
	tmp, err := os.MkdirTemp("", "kgz-shots-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "saved.go")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return err
	}
	doc, err := view.OpenDocument(context.Background(), filestore.Local{}, path, buffer.Options{})
	if err != nil {
		return err
	}
	defer doc.Close()
	f, _, err := newShooterDoc(dir, n, doc, font, sys)
	if err != nil {
		return err
	}
	defer f.o.Release()
	f.o.Type("// edited")
	if _, err := f.shot("status-modified"); err != nil {
		return err
	}
	f.o.Send(cmd('S', 0))
	doc.WaitSave()
	if _, err := f.shot("status-saved"); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte("someone else wrote this\n"), 0o644); err != nil {
		return err
	}
	f.o.Type(" again")
	f.o.Send(cmd('S', 0))
	doc.WaitSave()
	if _, err := f.shot("status-changed-on-disk"); err != nil {
		return err
	}

	// bytes that are not UTF-8: read-only, with the reason in the strip
	bad := filepath.Join(tmp, "latin1.txt")
	if err := os.WriteFile(bad, []byte("caf\xe9 au lait\nna\xefve\nplain line\n"), 0o644); err != nil {
		return err
	}
	rdoc, err := view.OpenDocument(context.Background(), filestore.Local{}, bad, buffer.Options{})
	if err != nil {
		return err
	}
	defer rdoc.Close()
	r, _, err := newShooterDoc(dir, n, rdoc, font, sys)
	if err != nil {
		return err
	}
	defer r.o.Release()
	r.o.Type("this is refused")
	_, err = r.shot("read-only-invalid-utf8")
	return err
}
