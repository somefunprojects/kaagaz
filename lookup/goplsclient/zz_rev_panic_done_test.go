package goplsclient

import (
	"bufio"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type zzRevPanicAfterGateReader struct {
	r       io.ReadCloser
	arm     atomic.Bool
	trigger chan struct{}
}

func (p *zzRevPanicAfterGateReader) Read(b []byte) (int, error) {
	if p.arm.Load() {
		<-p.trigger
		panic("zz_rev_panic_done: readLoop panic")
	}
	return p.r.Read(b)
}

func (p *zzRevPanicAfterGateReader) Close() error {
	return p.r.Close()
}

// Finding (BIG): startInitialized (lookup/goplsclient/client.go:216-225) still
// starts stderrLoop, writeLoop, readLoop and waitLoop with safego.Go while each
// loop defers c.wg.Done() inside its own body. When a loop panics, c.wg.Done()
// runs before report (Options.OnPanic, lookup/front's fr.die), so Client.Close
// / Shutdown returns before OnPanic has finished.
func TestZZRevPanicDoneCloseWaitsForLoopPanicReport(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	var srvWg sync.WaitGroup
	srvWg.Add(1)
	go func() {
		defer srvWg.Done()
		defer func() { _ = s2cW.Close() }()
		defer func() { _ = c2sR.Close() }()
		br := bufio.NewReader(c2sR)
		for {
			frame, err := readFrame(br)
			if err != nil {
				return
			}
			_ = frame
			// Answer initialize; ignore notifications and shutdown.
			if err := writeMockFrame(s2cW, mockServerMsg{
				JSONRPC: "2.0",
				ID:      []byte("1"),
				Result:  []byte(`{"capabilities":{}}`),
			}); err != nil && !errors.Is(err, io.ErrClosedPipe) {
				return
			}
			// Drain until closed.
			for {
				if _, err := readFrame(br); err != nil {
					return
				}
			}
		}
	}()
	t.Cleanup(func() {
		_ = c2sW.Close()
		_ = s2cR.Close()
		srvWg.Wait()
	})

	pr := &zzRevPanicAfterGateReader{r: s2cR, trigger: make(chan struct{})}
	entered, ended := make(chan struct{}), make(chan struct{})
	var enterOnce sync.Once
	var closed, late atomic.Bool

	report := func(string, any, []byte) {
		enterOnce.Do(func() {
			close(entered)
			time.Sleep(200 * time.Millisecond)
			late.Store(closed.Load())
			close(ended)
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := startInitialized(ctx, c2sW, pr, nil, nil, 0, nil, 20*time.Millisecond, report)
	if err != nil {
		t.Fatalf("startInitialized: %v", err)
	}

	// Arm the next readLoop Read to panic, then unblock readLoop's current Read
	// by writing one byte? Better: s2cW is still open; send a dummy notification
	// so the current Read returns, and the next Read sees arm==true and panics.
	pr.arm.Store(true)
	close(pr.trigger)
	_ = writeMockFrame(s2cW, mockServerMsg{JSONRPC: "2.0", Method: "window/logMessage", Params: []byte(`{}`)})

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: readLoop panic was not reported")
	}

	_ = c.Close()
	closed.Store(true)

	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the panic report never ended")
	}
	if late.Load() {
		t.Fatal("Client.Close returned before Options.OnPanic finished reporting readLoop's panic")
	}
}

type zzRevStallPanicWriter struct {
	w            io.WriteCloser
	arm          atomic.Bool
	panicOnClose atomic.Bool
	once         sync.Once
	closed       chan struct{}
}

func (w *zzRevStallPanicWriter) Write(p []byte) (int, error) {
	if w.arm.Load() {
		<-w.closed
		return 0, io.ErrClosedPipe
	}
	return w.w.Write(p)
}

func (w *zzRevStallPanicWriter) Close() error {
	w.once.Do(func() { close(w.closed) })
	_ = w.w.Close()
	if w.panicOnClose.Load() {
		panic("zz_rev_panic_done: watchdog stalled Close panic")
	}
	return nil
}

// Finding (BIG): writeLoop's write watchdog (lookup/goplsclient/client.go:702-708)
// defers safego.Catch before defer close(fired). By LIFO order, close(fired) runs
// before safego.Catch calls c.report, so writeLoop sees <-fired, exits, calls
// c.wg.Done(), and Client.Close() returns before c.report finishes.
func TestZZRevPanicDoneWatchdogCloseWaitsForReport(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	var srvWg sync.WaitGroup
	srvWg.Add(1)
	go func() {
		defer srvWg.Done()
		defer func() { _ = s2cW.Close() }()
		defer func() { _ = c2sR.Close() }()
		br := bufio.NewReader(c2sR)
		if _, err := readFrame(br); err != nil {
			return
		}
		if err := writeMockFrame(s2cW, mockServerMsg{
			JSONRPC: "2.0",
			ID:      []byte("1"),
			Result:  []byte(`{"capabilities":{}}`),
		}); err != nil {
			return
		}
		for {
			if _, err := readFrame(br); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = c2sW.Close()
		_ = s2cR.Close()
		srvWg.Wait()
	})

	sw := &zzRevStallPanicWriter{w: c2sW, closed: make(chan struct{})}
	entered, ended := make(chan struct{}), make(chan struct{})
	var enterOnce sync.Once
	var closed, late atomic.Bool

	report := func(string, any, []byte) {
		enterOnce.Do(func() {
			close(entered)
			time.Sleep(200 * time.Millisecond)
			late.Store(closed.Load())
			close(ended)
		})
	}

	prevStall := WriteStall
	WriteStall = 50 * time.Millisecond
	t.Cleanup(func() { WriteStall = prevStall })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := startInitialized(ctx, sw, s2cR, nil, nil, 0, nil, 500*time.Millisecond, report)
	if err != nil {
		t.Fatalf("startInitialized: %v", err)
	}
	sw.arm.Store(true)
	sw.panicOnClose.Store(true)

	// Enqueue one write that will stall on sw.Write until the watchdog calls sw.Close().
	c.enqueueFire(map[string]any{"jsonrpc": "2.0", "method": "zz/stall"}, false)

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: write watchdog panic was not reported")
	}

	_ = c.Close()
	closed.Store(true)

	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the watchdog panic report never ended")
	}
	if late.Load() {
		t.Fatal("Client.Close returned before Options.OnPanic finished reporting the write watchdog's panic")
	}
}
