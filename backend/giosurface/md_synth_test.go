package giosurface

import (
	"bytes"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/gomono"

	"github.com/somefunprojects/kaagaz/port"
)

// R83: markdown asks the code face for bold and italic. A host's face of
// one file has neither: the text is then emboldened or slanted, never drawn
// plain without a word; and a weight or slant never moves a caret.
type synthClient struct {
	fam  string
	data string
	f    port.FontSpec
	w    *float32
}

func (c synthClient) Event(port.Host, port.Event)     {}
func (c synthClient) TextInput() port.TextInputClient { return nil }
func (c synthClient) Frame(h port.Host, f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	if c.data != "" {
		s.(port.FontLoader).LoadFont(port.FontFile{Family: c.fam, Data: c.data})
	}
	cv.Fill(port.R(0, 0, 220, 40), 0xffffffff)
	l := s.ShapeLine("Bold mark", []port.FontRun{{Len: 9, Font: c.f}})
	*c.w = l.Width
	cv.Glyphs(l, 0, 9, port.Point{X: 4, Y: 28}, 0x000000ff)
}

func TestSynthBoldAndItalicForAOneFileHostFace(t *testing.T) {
	for _, c := range []struct{ fam, data string }{{"Go Mono", ""}, {"Host Mono", string(gomono.TTF)}} {
		var pix [][]byte
		var ws []float32
		for _, v := range []port.FontSpec{{Weight: 400}, {Weight: 700}, {Weight: 400, Italic: true}} {
			v.Family, v.Size = c.fam, 20
			var w float32
			o, err := NewOffscreen(synthClient{c.fam, c.data, v, &w}, OffscreenOptions{Width: 220, Height: 40})
			if err != nil {
				t.Skip(err)
			}
			o.Frame(time.Now())
			im, _, err := o.Render()
			if err != nil {
				t.Fatal(err)
			}
			pix, ws = append(pix, bytes.Clone(im.Pix)), append(ws, w)
			o.Release()
		}
		if bytes.Equal(pix[0], pix[1]) || bytes.Equal(pix[0], pix[2]) {
			t.Errorf("%s: bold or italic is drawn as the regular face", c.fam)
		}
		if ws[0] != ws[1] || ws[0] != ws[2] {
			t.Errorf("%s: advances regular %v bold %v italic %v: a style moves the caret", c.fam, ws[0], ws[1], ws[2])
		}
	}
}
