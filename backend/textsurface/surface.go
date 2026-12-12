// Package textsurface is a second implementation of the surface port
// (package port): it paints a client's frames into a grid of cells
// (character, colours, thin marks) with a deterministic cell shaper, and
// writes them as text that tests and agents can read and diff. It needs no
// display, no GPU and no fonts, and gives the same frame on every machine.
//
// It is not a terminal: no escape codes, no pty, no input decoding. Input
// is fed by the caller as port events, as backend/giosurface's Offscreen
// takes it.
//
// Geometry stays in logical pixels, as the port says: a cell is CellW by
// CellH logical px, the frame is Cols*CellW by Rows*CellH, the scale is 1.
// Pick CellH equal to the client's row height (view.Editor: the font size
// times 1.5, rounded; 21 for 14 px) so that rows of text land on rows of
// cells; CellW is the width the shaper gives every cell (8 by default).
package textsurface

import (
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Options size a surface. Zero CellW, CellH mean 8 and 21.
type Options struct {
	Cols, Rows   int
	CellW, CellH float32
	Palette      Palette
}

// Surface drives a port.Client without a display.
type Surface struct {
	client  port.Client
	grid    *Grid
	shaper  Shaper
	palette Palette

	pending   []port.Event
	clipboard string
	dirty     bool
	woken     atomic.Bool
	wake      time.Time
	cursor    port.Cursor
	frames    int
}

// New makes a surface and focuses the client, as a window is focused after
// its first frame.
func New(client port.Client, o Options) *Surface {
	if o.CellW == 0 {
		o.CellW = 8
	}
	if o.CellH == 0 {
		o.CellH = 21
	}
	s := &Surface{client: client, shaper: Shaper{CellW: o.CellW, CellH: o.CellH}, palette: o.Palette, dirty: true}
	s.grid = newGrid(max(1, o.Cols), max(1, o.Rows), o.CellW, o.CellH)
	if wk, ok := client.(port.Wakeable); ok {
		wk.SetWake(func() { s.woken.Store(true) })
	}
	s.Send(port.FocusEvent{Focused: true})
	return s
}

// Shaper is the surface's cell shaper.
func (s *Surface) Shaper() port.Shaper { return s.shaper }

// Resize changes the grid, as a window resize would.
func (s *Surface) Resize(cols, rows int) {
	s.grid = newGrid(max(1, cols), max(1, rows), s.grid.CellW, s.grid.CellH)
	s.dirty = true
}

// Size is the frame's size in logical px.
func (s *Surface) Size() port.Point {
	return port.Point{X: float32(s.grid.Cols) * s.grid.CellW, Y: float32(s.grid.Rows) * s.grid.CellH}
}

// CellCenter is the logical point at the middle of a cell: where a pointer
// event "at row r, column c" lands.
func (s *Surface) CellCenter(r, c int) port.Point {
	return port.Point{X: (float32(c) + 0.5) * s.grid.CellW, Y: (float32(r) + 0.5) * s.grid.CellH}
}

// CellAt is the cell a logical point lies in.
func (s *Surface) CellAt(p port.Point) (r, c int) {
	return int(p.Y / s.grid.CellH), int(p.X / s.grid.CellW)
}

// Send delivers input events to the client, in order.
func (s *Surface) Send(evs ...port.Event) {
	for _, e := range evs {
		s.client.Event(s, e)
	}
}

// Type inserts committed text the way a window does: it replaces the
// client's selection through its TextInputClient.
func (s *Surface) Type(text string) {
	ti := s.client.TextInput()
	if ti == nil {
		return
	}
	a, b := ti.Selection()
	ti.ReplaceText(min(a, b), max(a, b), text)
	s.dirty = true
}

// Frame delivers the answers to the client's requests (a paste) and builds
// one frame at time now into the grid.
func (s *Surface) Frame(now time.Time) {
	if len(s.pending) > 0 {
		p := s.pending
		s.pending = nil
		s.Send(p...)
	}
	s.dirty, s.wake = false, time.Time{}
	s.woken.Store(false)
	s.grid.reset()
	s.client.Frame(s, port.FrameInfo{Now: now, Size: s.Size(), Scale: 1}, s.grid, s.shaper)
	for len(s.grid.xf) > 0 { // a client that left clips open: the frame is still read
		s.grid.Pop()
	}
	s.grid.resolve()
	s.frames++
}

// Frames counts the frames built.
func (s *Surface) Frames() int { return s.frames }

// Grid is the last frame.
func (s *Surface) Grid() *Grid { return s.grid }

// Dump is the last frame as text (see Grid.Dump).
func (s *Surface) Dump() string { return s.grid.Dump(s.palette, s.grid.All()) }

// DumpRegion is part of the last frame as text.
func (s *Surface) DumpRegion(rg Region) string { return s.grid.Dump(s.palette, rg) }

// Dirty reports whether the client asked for a frame since the last.
func (s *Surface) Dirty() bool { return s.dirty || s.woken.Load() }

// WakeAt is the earliest timed redraw asked for (zero: none).
func (s *Surface) WakeAt() time.Time { return s.wake }

// Clipboard is what the client last wrote; SetClipboard is what a paste
// request is answered with.
func (s *Surface) Clipboard() string     { return s.clipboard }
func (s *Surface) SetClipboard(t string) { s.clipboard = t }

// Cursor is the pointer cursor the client last asked for.
func (s *Surface) Cursor() port.Cursor { return s.cursor }

// ---------------------------------------------------------------- port.Host

func (s *Surface) Invalidate() { s.dirty = true }

func (s *Surface) InvalidateAt(t time.Time) {
	if s.wake.IsZero() || t.Before(s.wake) {
		s.wake = t
	}
}

func (s *Surface) WriteClipboard(t string) { s.clipboard = t }

func (s *Surface) RequestPaste() {
	s.pending = append(s.pending, port.PasteEvent{Text: s.clipboard})
	s.dirty = true
}

func (s *Surface) SetCursor(c port.Cursor) { s.cursor = c }

func (s *Surface) RequestFocus() {}
