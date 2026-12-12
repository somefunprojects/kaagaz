package ui

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// rev11gCanvas notes the strings that are painted wider than their clip.
type rev11gCanvas struct {
	testCanvas
	clips []port.Rect
	cut   map[string]float32
}

func (c *rev11gCanvas) PushClip(r port.Rect)        { c.clips = append(c.clips, r) }
func (c *rev11gCanvas) PushTransform(a port.Affine) { c.clips = append(c.clips, port.Rect{}) }
func (c *rev11gCanvas) Pop()                        { c.clips = c.clips[:len(c.clips)-1] }
func (c *rev11gCanvas) Glyphs(l *port.ShapedLine, _, _ int, at port.Point, _ port.Color) {
	if n := len(c.clips); n > 0 && c.clips[n-1].Dx() > 0 {
		if over := at.X + l.Width - c.clips[n-1].Max.X; over > 0.5 {
			c.cut[l.Text] = over
		}
	}
}

// rev11g, R71 3, SMALL: the list is sized by the name with the most bytes,
// not the widest, so one CJK or accented name (or, in a proportional face,
// a run of narrow letters) makes it cut a wider name mid-letter, with no
// ellipsis, in a pane that has room for it.
func TestZZRev11gListShowsItsWidestName(t *testing.T) {
	const bytesMost, widest = "設計の決定事項と未解決の質問.md", "architecture_decisions_open_questions.md"
	if len(bytesMost) <= len(widest) {
		t.Fatal("setup: the first name should have more bytes")
	}
	w, s := rev11gTree(t, port.Point{X: 1280, Y: 800}, bytesMost, widest)
	s.pressCrumb("pkg")
	c := &rev11gCanvas{cut: map[string]float32{}}
	w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, c, testShaper{W: 8})
	if over, ok := c.cut[widest]; ok {
		t.Errorf("%q is cut by %v px in a list %v px wide, in a pane %v px wide", widest, over, w.lay.dropR.Dx(), w.fileTitleRect().Dx())
	}
}
