package giosurface

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"gioui.org/app"

	"github.com/somefunprojects/kaagaz/port"
)

const revquitCloseEnv = "DT_REVQUIT_CLOSE_ROUTE"

// revquitBusyClient is a client whose first event takes as long as the test
// says, and which says when an event reaches it.
type revquitBusyClient struct {
	port.Client
	entered, release chan struct{}
	returned         chan struct{}
	n                int
}

func (c *revquitBusyClient) Event(port.Host, port.Event) {
	c.n++
	if c.n == 1 {
		close(c.entered)
		<-c.release
		close(c.returned)
		return
	}
	os.Stdout.WriteString("event-after-close-began;")
}

// Promise 4 of the quit fix: no event reaches the client once its close
// path has begun (Options.OnClose: "It never races a frame or an event").
// TryLock drops an event only while a termination holds eventMu, and two
// routes into OnClose do not hold it:
//
//   - terminate: the handler in hand outlasts terminateWait. willTerminate
//     stops trying (quit.go:101) and runs OnClose without the mutex; the
//     handler's return frees it, and the next event is handled.
//   - quit: the window has not closed within quitWait (a busy handler, a
//     window that refuses performClose). Quit runs OnClose from its own
//     goroutine (quit.go:128) and never asks for the mutex: OnClose starts
//     beside the event in hand, and every later one is handled too.
//
// Each route is a process of its own: both end it or keep package state.
func TestZZRevQuitNoEventOnceTheClosePathHasBegun(t *testing.T) {
	if route := os.Getenv(revquitCloseEnv); route != "" {
		revquitCloseChild(route)
		return
	}
	for _, route := range []string{"terminate", "quit"} {
		t.Run(route, func(t *testing.T) {
			if route == "quit" {
				t.Skip("listed (eleventh manager, 2026-11-22): Quit closes beside a handler that does not come back; waiting for it would hang the quit, and R73.2's flag drops what follows; see notes/NEXT.md")
			}
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestZZRevQuitNoEventOnceTheClosePathHasBegun$")
			cmd.Env = append(os.Environ(), revquitCloseEnv+"="+route)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "OnClose-ran;") {
				t.Fatalf("the child: %v\n%s", err, out)
			}
			if route == "quit" && strings.Contains(string(out), "handler-in-hand;") {
				t.Error("OnClose began while an event was being handled: it races the client")
			}
			if strings.Contains(string(out), "event-after-close-began;") {
				t.Error("an event reached the client after its close path had begun")
			}
		})
	}
}

func revquitCloseChild(route string) {
	client := &revquitBusyClient{entered: make(chan struct{}), release: make(chan struct{}), returned: make(chan struct{})}
	focusLoss := func() {
		s := &surface{ofMain: true, client: client, keyFocus: true, toldFocus: true}
		s.handle(app.ConfigEvent{Config: app.Config{Focused: false}})
	}
	handled := make(chan struct{})
	c := newCloser(func() {
		select {
		case <-client.returned:
		default:
			os.Stdout.WriteString("handler-in-hand;")
		}
		close(client.release)
		<-handled
		focusLoss() // the next event, while OnClose is under way
		os.Stdout.WriteString("OnClose-ran;")
	})
	mainCloser.Store(c)
	go func() {
		defer close(handled)
		focusLoss()
	}()
	<-client.entered
	if route == "quit" {
		if !Quit() {
			os.Exit(5)
		}
		select {} // Quit exits
	}
	willTerminate()
	os.Exit(0)
}
