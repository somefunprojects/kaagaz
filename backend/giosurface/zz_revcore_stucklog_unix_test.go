//go:build unix

package giosurface

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

const revcoreStuckLogEnv = "DT_REVCORE_STUCKLOG"

// revcoreLogging is a client whose event in hand writes a log line, as a
// caught panic of ui's does ("ui: internal error in event").
type revcoreLogging struct {
	port.Client
	entered chan struct{}
}

func (c revcoreLogging) Event(h port.Host, e port.Event) {
	if f, ok := e.(port.FocusEvent); ok && !f.Focused {
		close(c.entered)
		display.Logf("ui: internal error in event")
	}
}

// R73 promise 4: never a quit that hangs. A log line written before the quit
// waits for stderr's reader (a pipe nobody drains, a terminal stopped with
// ctrl-S) and holds the logger's lock. LogWithoutWaiting gives up waiting
// for that lock after a second and puts nothing in its place; the close then
// says what it missed (quit.go:68) and waits for the same lock for ever,
// after OnClose, on the main thread. On editor the process exits here.
func TestZZRevCoreALogLineFromBeforeTheQuitDoesNotHangIt(t *testing.T) {
	if os.Getenv(revcoreStuckLogEnv) != "" {
		ed := view.NewEditor(view.NewDocument("text\n", buffer.Options{}), testFont)
		c := revcoreLogging{Client: ed, entered: make(chan struct{})}
		s := &surface{ofMain: true, client: ed, renderer: newRenderer(false)}
		var r input.Router
		var ops op.Ops
		now := time.Now()
		for range 2 {
			ops.Reset()
			s.build(layout.Context{Ops: &ops, Now: now, Source: r.Source(),
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(rigSize)}, now, rigSize)
			r.Frame(&ops)
		}
		s.client = c
		s.keyFocus, s.toldFocus = true, true
		mainCloser.Store(newCloser(func() {}))
		go s.handle(app.ConfigEvent{Config: app.Config{Focused: false}})
		<-c.entered
		time.Sleep(200 * time.Millisecond)
		willTerminate()
		os.Exit(0)
	}
	for _, read := range []bool{true, false} {
		name := "control: stderr is read"
		if !read {
			name = "stderr is not read"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), terminateWait+10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestZZRevCoreALogLineFromBeforeTheQuitDoesNotHangIt$")
			cmd.Env = append(os.Environ(), revcoreStuckLogEnv+"=1")
			if !read {
				r, w, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				defer w.Close()
				revcoreFill(t, w)
				cmd.Stderr = w
			}
			err := cmd.Run()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatal("the quit hung saying what it missed: the logger's lock is behind a line from before the quit")
			}
			if err != nil {
				t.Fatalf("the quit ended with %v", err)
			}
		})
	}
}

// revcoreFill fills the pipe to its last byte.
func revcoreFill(t *testing.T, w *os.File) {
	t.Helper()
	for _, size := range []int{4096, 1} {
		if err := w.SetWriteDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		for {
			if _, err := w.Write(make([]byte, size)); err != nil {
				if !errors.Is(err, os.ErrDeadlineExceeded) {
					t.Fatal(err)
				}
				break
			}
		}
	}
}
