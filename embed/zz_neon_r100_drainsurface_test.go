package embed

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// zzNeonDrainSurface blocks rounds 1 and 2 of callSurface so that a 3rd
// queued call (Focus) is handed off to drainSurface, where it panics.
type zzNeonDrainSurface struct {
	surface
	armed     atomic.Bool
	r1Entered chan struct{}
	r1Release chan struct{}
	r2Entered chan struct{}
	r2Release chan struct{}
	panicked  atomic.Bool
}

func (s *zzNeonDrainSurface) SetFrame(x, y, w, h float32) {
	if s.armed.Load() {
		select {
		case s.r1Entered <- struct{}{}:
			<-s.r1Release
		default:
		}
	}
	s.surface.SetFrame(x, y, w, h)
}

func (s *zzNeonDrainSurface) SetHidden(h bool) {
	if s.armed.Load() {
		select {
		case s.r2Entered <- struct{}{}:
			<-s.r2Release
		default:
		}
	}
	s.surface.SetHidden(h)
}

func (s *zzNeonDrainSurface) Focus() {
	if s.panicked.CompareAndSwap(false, true) {
		panic("view Focus bug in drainSurface")
	}
	s.surface.Focus()
}

// R100 (review): when callSurface hands queued view calls off to drainSurface
// (3rd+ round), a panic in a view call is only logged and never stops the
// editor or notifies the host (EvStopped / ErrStopped).
func TestZZNeonR100DrainSurfacePanicStopsEditor(t *testing.T) {
	hcLax(t)
	h := &host{t: t}
	m := &fakeMaker{}
	ds := &zzNeonDrainSurface{
		r1Entered: make(chan struct{}, 1),
		r1Release: make(chan struct{}),
		r2Entered: make(chan struct{}, 1),
		r2Release: make(chan struct{}),
	}
	ed, err := newEditor(Options{
		Root:    "/ws",
		Store:   newMemStore(map[string]string{"/ws/a.go": sample}),
		OnEvent: h.onEvent,
	}, func(c port.Client, o surfaceOptions) (surface, error) {
		sf, err := m.make(c, o)
		ds.surface = sf
		return ds, err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ed.CloseDiscard()
		select {
		case <-ed.Done():
		case <-time.After(5 * time.Second):
			t.Error("cleanup: Done did not close")
		}
	}()
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	ds.armed.Store(true)

	// Round 1: SetFrame blocks inside callSurface.
	r1Done := make(chan struct{})
	go func() {
		ed.SetFrame(0, 0, 400, 300)
		close(r1Done)
	}()
	select {
	case <-ds.r1Entered:
	case <-time.After(5 * time.Second):
		t.Fatal("setup: round 1 SetFrame did not start")
	}
	// Queue round 2 (SetHidden) while round 1 is running; returns immediately.
	ed.SetHidden(false)
	// Release round 1 so callSurface moves to round 2 (SetHidden).
	close(ds.r1Release)
	select {
	case <-ds.r2Entered:
	case <-time.After(5 * time.Second):
		t.Fatal("setup: round 2 SetHidden did not start")
	}
	// Queue round 3 (Focus) while round 2 is running -> callSurface will spawn drainSurface.
	ed.Focus()
	close(ds.r2Release)
	select {
	case <-r1Done:
	case <-time.After(5 * time.Second):
		t.Fatal("setup: round 1 caller did not return")
	}

	waitFor(t, "drainSurface to call Focus", func() bool { return ds.panicked.Load() })
	time.Sleep(150 * time.Millisecond)
	if !errors.Is(ed.Err(), ErrStopped) {
		t.Fatalf("panic in drainSurface did not stop the editor: Err() = %v, want ErrStopped", ed.Err())
	}
	if n := len(h.seen(EvStopped)); n != 1 {
		t.Fatalf("EvStopped told %d times after drainSurface panic, want 1", n)
	}
}
