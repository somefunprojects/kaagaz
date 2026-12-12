//go:build darwin && !ios

package giosurface

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/app"
)

const (
	quitChildRoute = "DT_TEST_QUIT_ROUTE"
	quitChildDir   = "DT_TEST_QUIT_DIR"
)

// The hang of 2026-11-22. -[NSApplication terminate:] posts
// NSApplicationWillTerminateNotification, then closes every window
// (_deallocHardCore:) and only then calls exit. Closing the key window is a
// focus loss, which Gio delivers on the main thread, waiting until the
// window's goroutine has handled it; that goroutine waited for eventMu.
//
// Each case is a process of its own (this test, run again), because what is
// asked is how the process ends: it drives the real notification path and
// then delivers that focus loss as Gio does. No window, no application.
// OnClose stands for the save, slower than both of quit.go's waits where
// the route allows it: the process must end, and only when that save is
// whole (save review 7).
func TestAQuitEndsTheProcessOnceOnCloseHasReturned(t *testing.T) {
	if route := os.Getenv(quitChildRoute); route != "" {
		quitChild(route, os.Getenv(quitChildDir))
		return
	}
	for _, route := range []string{
		"terminate",        // cmd-Q, the Dock's Quit, a logout
		"close+terminate",  // cmd-Q while the closed window's OnClose saves
		"signal+terminate", // a save quicker than quitWait: Quit leaves the exit to others
	} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAQuitEndsTheProcessOnceOnCloseHasReturned$")
			cmd.Env = append(os.Environ(), quitChildRoute+"="+route, quitChildDir+"="+dir)
			out, err := cmd.CombinedOutput()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Errorf("the process did not end: it hung with its window locked\n%s", out)
			} else if err != nil {
				t.Errorf("the process ended with %v, want status 0\n%s", err, out)
			}
			if got, err := os.ReadFile(filepath.Join(dir, "saved")); err != nil || string(got) != "begun;whole;" {
				t.Errorf("at the process's end the save was %q (%v), want it whole, and once", got, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "went-on")); err == nil {
				t.Error("the termination handed the process back to AppKit after OnClose: it went on to close the window")
			}
		})
	}
}

func quitChild(route, dir string) {
	started := make(chan struct{})
	c := newCloser(func() {
		f, err := os.OpenFile(filepath.Join(dir, "saved"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			os.Exit(4)
		}
		f.WriteString("begun;")
		close(started)
		save := terminateWait + 600*time.Millisecond
		if route == "signal+terminate" {
			save = quitWait / 10 // a longer one is ended by Quit's own exit
		}
		time.Sleep(save)
		f.WriteString("whole;")
		f.Close()
	})
	mainCloser.Store(c)
	observeTerminate()

	// The window's goroutine, and Gio's rendezvous with it (deliverEvent).
	s := &surface{ofMain: true, client: &heardClient{}}
	events, handled := make(chan app.ConfigEvent), make(chan struct{})
	go func() {
		for e := range events {
			s.handle(e)
			handled <- struct{}{}
		}
	}()
	deliver := func(focused bool) {
		events <- app.ConfigEvent{Config: app.Config{Focused: focused}}
		<-handled
	}
	deliver(true)

	switch route {
	case "close+terminate":
		go c.run()
		<-started
	case "signal+terminate":
		if !Quit() {
			os.Exit(5)
		}
	}
	postWillTerminate()

	// Reached only if the notification returned to AppKit.
	if err := os.WriteFile(filepath.Join(dir, "went-on"), nil, 0o600); err != nil {
		os.Exit(4)
	}
	deliver(false)
	os.Exit(3)
}

// The host of an embedded view terminates: there is no window of Main's,
// so nothing is run, exited or locked.
func TestATerminatingHostOfAnEmbeddedViewIsLeftAlone(t *testing.T) {
	if mainCloser.Load() != nil {
		t.Fatal("a test before this one left a window of Main's")
	}
	observeTerminate()
	postWillTerminate() // returns, or it has exited the host
	if !eventMu.TryLock() {
		t.Fatal("the host's termination left eventMu taken")
	}
	eventMu.Unlock()
	client := &heardClient{}
	s := &surface{client: client, keyFocus: true, toldFocus: true}
	s.handle(app.ConfigEvent{Config: app.Config{Focused: false}})
	if client.events.Load() != 1 {
		t.Error("the host's view no longer hears its events")
	}
}
