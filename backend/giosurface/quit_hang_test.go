package giosurface

import (
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/app"

	"github.com/somefunprojects/kaagaz/port"
)

// heardClient counts the events that reach the client.
type heardClient struct {
	port.Client
	events atomic.Int32
}

func (c *heardClient) Event(port.Host, port.Event) { c.events.Add(1) }

// A termination that has run OnClose and has not (or not yet) ended the
// process: AppKit still sends the window events (terminate: closes every
// window before it exits, and the key window then loses focus), and the
// main thread waits in Gio until each is handled. None may wait for
// eventMu, which is never given back, and none may reach the closed client.
func TestAnEventAfterTerminationNeitherWaitsNorReachesTheClient(t *testing.T) {
	var closed atomic.Int32
	mainCloser.Store(newCloser(func() { closed.Add(1) }))
	defer mainCloser.Store(nil)
	client := &heardClient{}
	s := &surface{ofMain: true, client: client, keyFocus: true, toldFocus: true}
	willTerminate()

	handled := make(chan struct{})
	go func() {
		defer close(handled)
		s.handle(app.ConfigEvent{Config: app.Config{Focused: false}})
	}()
	select {
	case <-handled:
		eventMu.Unlock() // willTerminate keeps it; the tests that follow need it
	case <-time.After(2 * time.Second):
		t.Error("the focus loss that follows a termination waits for eventMu for good: the window is locked and the main thread with it")
		eventMu.Unlock()
		<-handled
		return
	}
	if n := client.events.Load(); n != 0 {
		t.Errorf("%d events reached the closed client", n)
	}
	if n := closed.Load(); n != 1 {
		t.Errorf("OnClose ran %d times", n)
	}
}
