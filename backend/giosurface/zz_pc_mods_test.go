package giosurface

import (
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// When an embedded GioView is NOT the first responder (focus is in a host
// widget inside the key window, so s.platBlurred=true and s.toldFocus=false),
// holding Cmd over the view underlines / sets CursorPointer via dtvFlagsChanged.
// If the parent window then loses focus (hostKey becomes false) while Cmd is
// held, surface must clear s.mods and notify the client so hover/cursor do
// not remain stuck.
func TestZZPCUnfocusedWindowFocusLostClearsCmdHover(t *testing.T) {
	c := &modHoverClient{ed: view.NewEditor(view.NewDocument("func Helper() {}\n", buffer.Options{}), testFont)}
	keyWin := true
	s := &surface{
		client:      c,
		renderer:    newRenderer(false),
		platBlurred: true,
		hostKey:     func() bool { return keyWin },
	}
	g := &shapeRig{s: s, q: new(input.Router), now: time.Unix(1_700_000_000, 0)}
	g.frame()

	// Move pointer over the unfocused view, then press Cmd.
	g.q.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(100, 100)})
	if got := g.frame(); got != pointer.CursorText {
		t.Fatalf("plain hover cursor = %v, want CursorText", got)
	}
	g.q.Queue(key.Event{Name: key.NameCommand, State: key.Press})
	if got := g.frame(); got != pointer.CursorPointer {
		t.Fatalf("Cmd down over unfocused view: cursor = %v, want CursorPointer", got)
	}

	// Parent window resigns key while Cmd is held (s.toldFocus was already false).
	keyWin = false
	got := g.frame()
	if s.mods != 0 {
		t.Fatalf("after window lost focus while Cmd held: s.mods = %v, want 0", s.mods)
	}
	if c.cmd {
		t.Fatal("client still sees Cmd held after window lost focus")
	}
	if got != pointer.CursorText {
		t.Fatalf("after window lost focus: cursor = %v, want CursorText", got)
	}
}

// Leaving the editor while Cmd is held resets surface mods and cursor shape to
// CursorDefault.
func TestZZPCCursorOnPointerLeaveWhileCmdHeld(t *testing.T) {
	c := &modHoverClient{ed: view.NewEditor(view.NewDocument("func Helper() {}\n", buffer.Options{}), testFont)}
	g := &shapeRig{s: &surface{client: c, renderer: newRenderer(false)}, q: new(input.Router), now: time.Unix(1_700_000_000, 0)}
	g.frame()

	g.q.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(100, 100)})
	g.frame()
	g.q.Queue(key.Event{Name: key.NameCommand, State: key.Press})
	if got := g.frame(); got != pointer.CursorPointer {
		t.Fatalf("Cmd down cursor = %v, want CursorPointer", got)
	}

	// Pointer leaves the view bounds while Cmd stays held.
	g.q.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(-20, -20), Modifiers: key.ModCommand})
	g.frame()
	got := g.frame()
	if got != pointer.CursorDefault {
		t.Fatalf("after pointer left while Cmd held: cursor = %v, want CursorDefault", got)
	}
	if g.s.mods != 0 {
		t.Fatalf("after pointer left while Cmd held: s.mods = %v, want 0", g.s.mods)
	}
}
