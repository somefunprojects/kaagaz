package wire

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire/inproc"
)

type zzRevPanicShowEditor struct {
	*fakeEditor
}

func (e *zzRevPanicShowEditor) Show(context.Context, ShowRequest) (ViewInfo, error) {
	panic("zz_rev_panic_done: Show panicked in wire request")
}

// Finding (BIG): server.request (wire/server.go:181-195) still uses safego.Go
// and calls s.wg.Done() inside the inner defer before s.l.report (Options.OnPanic)
// and s.answer run. When a request handler panics, Serve (s.wg.Wait()) and
// ServeListener (wg.Wait()) can return before Options.OnPanic finishes.
// This also breaks embed's Promise (2): embed/serve.go runs ServeListener on
// e.wg, so Done can close before e.ownPanicked records the *PanicError in Err.
func TestZZRevPanicDoneServeWaitsForRequestPanicReport(t *testing.T) {
	l := inproc.Listen(t.Name())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	entered, ended := make(chan struct{}), make(chan struct{})
	var enterOnce sync.Once
	var returned, late atomic.Bool

	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = ServeListener(ctx, l, &zzRevPanicShowEditor{fakeEditor: newFake()}, Options{
			Peer: "editor",
			OnPanic: func(string, any, []byte) {
				enterOnce.Do(func() {
					close(entered)
					time.Sleep(200 * time.Millisecond)
					late.Store(returned.Load())
					close(ended)
				})
			},
		})
	}()

	rw, err := l.Dial(ctx)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	c, err := NewClient(ctx, rw, Options{Peer: "test"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer c.Close()

	reqDone := make(chan struct{})
	go func() {
		defer close(reqDone)
		reqCtx, reqCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer reqCancel()
		_, _ = c.Show(reqCtx, ShowRequest{Kind: ShowFile, Ref: Ref{Path: "a.go"}})
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: request panic was not reported to Options.OnPanic")
	}

	cancel()
	select {
	case <-srvDone:
	case <-time.After(5 * time.Second):
		t.Fatal("ServeListener never returned after cancel")
	}
	returned.Store(true)

	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("Options.OnPanic never ended")
	}
	<-reqDone

	if late.Load() {
		t.Fatal("ServeListener (and Serve) returned before Options.OnPanic finished reporting the request panic")
	}
}
