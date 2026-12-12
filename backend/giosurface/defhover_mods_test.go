package giosurface

import (
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

type modHoverClient struct {
	ed     *view.Editor
	events []port.Event
	cmd    bool
	over   bool
}

func (c *modHoverClient) Event(h port.Host, e port.Event) {
	c.events = append(c.events, e)
	switch e := e.(type) {
	case port.PointerEvent:
		c.over = e.Kind != port.PointerLeave
		c.cmd = e.Mods == port.ModCmd
	case port.Stroke:
		if e.Key == port.KeyNone {
			c.cmd = e.Mods == port.ModCmd
			h.Invalidate()
		}
	}
	if c.over && c.cmd {
		h.SetCursor(port.CursorPointer)
	} else if c.over {
		h.SetCursor(port.CursorText)
	} else {
		h.SetCursor(port.CursorDefault)
	}
}

func (c *modHoverClient) Frame(h port.Host, _ port.FrameInfo, _ port.Canvas, _ port.Shaper) {
	if c.over && c.cmd {
		h.SetCursor(port.CursorPointer)
	} else if c.over {
		h.SetCursor(port.CursorText)
	} else {
		h.SetCursor(port.CursorDefault)
	}
}

func (c *modHoverClient) TextInput() port.TextInputClient { return c.ed.TextInput() }

// Bare modifier presses and releases (flagsChanged: on macOS -> key.Event for
// NameCommand / NameCtrl) must reach the client as port.Stroke{Key: KeyNone}
// with the current port.Mods and update the cursor shape on the very frame
// without any pointer movement.
func TestModifierOnlyEventsUpdateHoverAndCursor(t *testing.T) {
	c := &modHoverClient{ed: view.NewEditor(view.NewDocument("func Helper() {}\n", buffer.Options{}), testFont)}
	g := &shapeRig{s: &surface{client: c, renderer: newRenderer(false)}, q: new(input.Router), now: time.Unix(1_700_000_000, 0)}
	g.frame()

	// Move pointer into the view without modifiers -> I-beam cursor.
	g.q.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(100, 100)})
	if got := g.frame(); got != pointer.CursorText {
		t.Fatalf("plain hover cursor = %v, want CursorText", got)
	}

	// Press Cmd with NO pointer movement -> bare modifier stroke arrives and cursor becomes pointing hand.
	c.events = nil
	g.q.Queue(key.Event{Name: key.NameCommand, State: key.Press})
	if got := g.frame(); got != pointer.CursorPointer {
		t.Fatalf("after Cmd down (no pointer move): cursor = %v, want CursorPointer", got)
	}
	wantStroke := port.Stroke{Key: port.KeyNone, Mods: port.ModCmd}
	if len(c.events) != 1 || c.events[0] != wantStroke {
		t.Fatalf("after Cmd down: events = %#v, want [%#v]", c.events, wantStroke)
	}

	// Release Cmd with NO pointer movement -> bare modifier stroke with Mods=0 and cursor returns to I-beam.
	c.events = nil
	g.q.Queue(key.Event{Name: key.NameCommand, State: key.Release})
	if got := g.frame(); got != pointer.CursorText {
		t.Fatalf("after Cmd up (no pointer move): cursor = %v, want CursorText", got)
	}
	wantClear := port.Stroke{Key: port.KeyNone, Mods: 0}
	if len(c.events) != 1 || c.events[0] != wantClear {
		t.Fatalf("after Cmd up: events = %#v, want [%#v]", c.events, wantClear)
	}
}
