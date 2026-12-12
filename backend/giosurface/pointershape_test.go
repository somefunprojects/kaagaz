package giosurface

import (
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// shapeClient sets the pointer's shape as a frame paints (as ui's
// Workspace does, from what that frame painted), or as an event arrives.
type shapeClient struct {
	inFrame, inEvent port.Cursor
	setInEvent       bool
	ed               *view.Editor // the text input's: a surface asks for one
}

func (c *shapeClient) Event(h port.Host, e port.Event) {
	if c.setInEvent {
		h.SetCursor(c.inEvent)
	}
}

func (c *shapeClient) Frame(h port.Host, f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	cv.PushClip(port.R(0, 0, f.Size.X/2, f.Size.Y)) // an area inside: it takes the window's shape
	cv.Fill(port.R(0, 0, 10, 10), port.Color(0xff0000ff))
	cv.Pop()
	h.SetCursor(c.inFrame)
}

func (c *shapeClient) TextInput() port.TextInputClient { return c.ed.TextInput() }

type shapeRig struct {
	s   *surface
	q   *input.Router
	ops op.Ops
	now time.Time
}

func (g *shapeRig) frame() pointer.Cursor {
	g.now = g.now.Add(16 * time.Millisecond)
	g.ops.Reset()
	gtx := layout.Context{Ops: &g.ops, Now: g.now, Source: g.q.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(rigSize)}
	g.s.build(gtx, g.now, rigSize)
	g.q.Frame(&g.ops)
	return g.q.Cursor()
}

// The shape a frame's paint sets is the shape of that frame, never the
// next's: a scroll or a box opening under a still pointer shows its shape
// with the frame that shows it (the op follows the paint).
func TestShapeSetInPaintIsThatFramesShape(t *testing.T) {
	c := &shapeClient{inFrame: port.CursorText, ed: view.NewEditor(view.NewDocument("", buffer.Options{}), testFont)}
	g := &shapeRig{s: &surface{client: c, renderer: newRenderer(false)}, q: new(input.Router), now: time.Unix(1_700_000_000, 0)}
	g.frame()
	g.q.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(100, 100)})
	if got := g.frame(); got != pointer.CursorText {
		t.Fatalf("the frame's paint set an I-beam; the frame shows %v", got)
	}
	for _, want := range []port.Cursor{port.CursorPointer, port.CursorDefault, port.CursorText} {
		c.inFrame = want
		g.s.asked.Store(true) // the client asks (Invalidate, less the window): the pointer is still
		gio := map[port.Cursor]pointer.Cursor{port.CursorPointer: pointer.CursorPointer, port.CursorDefault: pointer.CursorDefault, port.CursorText: pointer.CursorText}[want]
		if got := g.frame(); got != gio {
			t.Fatalf("the frame's paint set %v; the frame shows %v", want, got)
		}
	}
}

// A frame whose paint is replayed (the client asked for none: a hover it
// let pass) shows the shape the frame's events set.
func TestShapeSetByAnEventInAReplayedFrame(t *testing.T) {
	c := &shapeClient{inFrame: port.CursorText, ed: view.NewEditor(view.NewDocument("", buffer.Options{}), testFont)}
	g := &shapeRig{s: &surface{client: c, renderer: newRenderer(false)}, q: new(input.Router), now: time.Unix(1_700_000_000, 0)}
	g.frame()
	g.q.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(100, 100)})
	g.frame()
	c.setInEvent, c.inEvent = true, port.CursorPointer
	painted := g.s.painted
	g.q.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(120, 100)})
	got := g.frame()
	if g.s.painted != painted {
		t.Skip("premise: the client painted; the replay is not what ran")
	}
	if got != pointer.CursorPointer {
		t.Fatalf("an event set a hand in a replayed frame; it shows %v", got)
	}
}
