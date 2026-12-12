package giosurface

import (
	"testing"

	"gioui.org/app"
	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

// closingClient is a client during whose first key the close path begins,
// as Quit's own exit and a termination that has waited terminateWait begin
// it: beside the event in hand, without eventMu.
type closingClient struct {
	port.Client
	close *closer
	keys  int
	after int
}

func (c *closingClient) Event(h port.Host, e port.Event) {
	if c.close.ranForTest() {
		c.after++
		return
	}
	if _, ok := e.(port.KeyEvent); ok {
		if c.keys++; c.keys == 1 {
			c.close.runAfter(func() string { return "" })
			return
		}
	}
	c.Client.Event(h, e)
}

func (c *closer) ranForTest() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// R73.2: once close has begun no further event is handled, neither the rest
// of the frame in hand nor the next event.
func TestNoEventOnceCloseHasBegun(t *testing.T) {
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer q.doc.Close()
	c := &closingClient{Client: q.s.client, close: newCloser(nil)}
	q.s.client = c
	mainCloser.Store(c.close)
	defer mainCloser.Store(nil)
	q.router.Queue(
		key.Event{Name: "K", Modifiers: key.ModShortcut, State: key.Press},
		key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press},
	)
	q.frame()
	if c.keys != 1 {
		t.Fatalf("the rig delivered %d keys before the close, want 1", c.keys)
	}
	if c.after != 0 {
		t.Errorf("%d events of the frame in hand reached the client after its close had begun", c.after)
	}
	c.after = 0
	q.s.keyFocus, q.s.toldFocus = true, true
	q.s.handle(app.ConfigEvent{Config: app.Config{Focused: false}})
	if c.after != 0 {
		t.Errorf("%d events handled after the close had begun", c.after)
	}
}
