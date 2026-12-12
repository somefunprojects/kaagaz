package giosurface

import (
	"slices"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// revquitKeys is the editor, and the order in which keys and the close path
// reached it.
type revquitKeys struct {
	*view.Editor
	got []string
}

func (c *revquitKeys) Event(h port.Host, e port.Event) {
	if k, ok := e.(port.KeyEvent); ok && (k.Rune == 's' || k.Rune == 'S') {
		c.got = append(c.got, "save")
	}
	c.Editor.Event(h, e)
}

// Promise 4 of the quit fix: none is lost while no quit is under way. A key
// is not the client's when AppKit delivers it: Gio queues it in the window's
// input.Router and the client hears it at the next frame (surface.drain).
// cmd-S and then cmd-Q with no frame between (both waited in the event
// queue while a slow frame was in hand) runs the close path with the save
// still in the router: it never starts, and the process exits with status 0.
// The person saved; the disk has the old text.
//
// Seen in the macOS guest at 1a9e994 with keys in the real input stream,
// cmd-S, 350 ms, cmd-Q, during a 1.2 s frame: 3 of 3 left the old text on
// disk; without the slow frame 3 of 3 saved. Older than the fix.
//
// Here: the surface's own frame code on Gio's own router, no window.
func TestZZRevQuitTheSaveKeyBeforeTheQuitReachesTheClient(t *testing.T) {
	client := &revquitKeys{Editor: view.NewEditor(view.NewDocument("text\n", buffer.Options{}), testFont)}
	s := &surface{ofMain: true, client: client, renderer: newRenderer(false)}
	var (
		router input.Router
		ops    op.Ops
		now    = time.Unix(1_700_000_000, 0)
	)
	frame := func() {
		ops.Reset()
		s.build(layout.Context{
			Ops: &ops, Now: now, Source: router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(rigSize),
		}, now, rigSize)
		router.Frame(&ops)
	}
	saveKey := key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press}
	frame()
	frame() // focused now

	// The control: with a frame, the key is the client's.
	router.Queue(saveKey)
	frame()
	if !slices.Equal(client.got, []string{"save"}) {
		t.Fatalf("the rig does not deliver cmd-S: %v", client.got)
	}
	client.got = nil

	// cmd-S is delivered and flushed; no quit is under way yet.
	router.Queue(saveKey)
	s.handle(app.ConfigEvent{Config: app.Config{Focused: true}})

	// Then cmd-Q, before the display link's next frame.
	mainCloser.Store(newCloser(func() { client.got = append(client.got, "close") }))
	defer mainCloser.Store(nil)
	willTerminate()
	defer eventMu.Unlock()
	if !slices.Equal(client.got, []string{"save", "close"}) {
		t.Errorf("the client got %v, want the cmd-S that came before the quit, then its close path: the save the person asked for never ran", client.got)
	}
}
