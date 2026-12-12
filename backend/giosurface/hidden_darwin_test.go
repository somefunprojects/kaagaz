//go:build darwin && !ios && giosurface_hidden && !giosurface_display

package giosurface

// The hidden-host rig: a real embedded view (real Gio, real Metal) in a
// host window that is never shown, in a process that never activates
// (hiddenhelp_darwin.go). Nothing reaches the screen; every test checks
// that too. It needs an awake display (Gio makes a display link) but no
// unlocked screen, and AppKit owns the main thread, hence the tag:
//
//	go test -tags giosurface_hidden -run TestHidden -v ./backend/giosurface

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	go func() {
		os.Exit(m.Run())
	}()
	hhAppRun()
	select {}
}

func hhOnMain(f func()) {
	done := make(chan struct{})
	postMain(func() { f(); close(done) })
	<-done
}

func hhWait(d time.Duration, cond func() bool) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

// hprobe is the real editor, with work to run on its goroutine at the
// next frame (as embed's jobs do) and a frame count.
type hprobe struct {
	*view.Editor
	frames atomic.Int64
	mu     sync.Mutex
	jobs   []func(*view.Editor)
	wake   func()
}

func (p *hprobe) SetWake(w func()) { p.wake = w; p.Editor.SetWake(w) }

func (p *hprobe) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	p.mu.Lock()
	jobs := p.jobs
	p.jobs = nil
	p.mu.Unlock()
	for _, j := range jobs {
		j(p.Editor)
	}
	p.Editor.Frame(h, f, c, s)
	p.frames.Add(1)
}

// do runs j on the view's goroutine before the next frame, and asks for it.
func (p *hprobe) do(j func(*view.Editor)) {
	p.mu.Lock()
	p.jobs = append(p.jobs, j)
	p.mu.Unlock()
	if p.wake != nil {
		p.wake()
	}
}

func newHProbe(name string) *hprobe {
	var sb strings.Builder
	for i := range 200 {
		fmt.Fprintf(&sb, "%s line %d\n", name, i)
	}
	ed := view.NewEditor(view.NewDocument(sb.String(), buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	return &hprobe{Editor: ed}
}

type hrig struct {
	win uintptr
	v   *View
	p   *hprobe
}

func newHRig(t *testing.T, w, h float32) *hrig {
	t.Helper()
	if !hhDisplayOK() {
		t.Skip("no display link (display asleep?): Gio cannot make a view")
	}
	r := &hrig{p: newHProbe("first")}
	hhOnMain(func() { r.win = hhWindowNew(float64(w)+40, float64(h)+40) })
	r.v = NewView(r.p, ViewOptions{Parent: r.win})
	r.v.SetFrame(10, 10, w, h)
	t.Cleanup(func() {
		r.v.Close()
		select {
		case <-r.v.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("view not done 5s after Close")
		}
		hhOnMain(func() { hhWindowClose(r.win) })
		r.checkOffScreen(t)
	})
	return r
}

// checkOffScreen: the rig's promise to the owner, nothing on screen.
func (r *hrig) checkOffScreen(t *testing.T) {
	t.Helper()
	var vis int
	var active bool
	hhOnMain(func() { vis, active = hhVisibleWindows(), hhAppActive() })
	if vis != 0 || active {
		t.Fatalf("RIG BROKE ITS PROMISE: %d visible windows, app active %v", vis, active)
	}
}

// STEP 1: does Gio run frames for a view in a host window that is not on
// screen? This logs what it finds; it fails only if nothing can be said.
func TestHiddenStep1FramesRun(t *testing.T) {
	r := newHRig(t, 400, 300)
	first := hhWait(3*time.Second, func() bool { return r.p.frames.Load() > 0 })
	t.Logf("first frame in a never-shown host window: %v (frames %d)", first, r.p.frames.Load())
	r.v.mu.Lock()
	att, det, hid := r.v.attached, r.v.detached, r.v.nHidden
	r.v.mu.Unlock()
	t.Logf("rig: view attached %v detached %v natively hidden %v, Err %v, Gio frames (all surfaces) %d", att, det, hid, r.v.Err(), gioFrames.Load())
	r.checkOffScreen(t)
	n0 := r.p.frames.Load()
	var moved atomic.Bool
	r.p.do(func(ed *view.Editor) { ed.ReplaceText(0, ed.Len(), "changed while hidden\n"); moved.Store(true) })
	ran := hhWait(3*time.Second, func() bool { return moved.Load() })
	t.Logf("a job + wake after that: ran %v, frames %d -> %d", ran, n0, r.p.frames.Load())
	r.v.SetHidden(true)
	time.Sleep(200 * time.Millisecond)
	n1 := r.p.frames.Load()
	moved.Store(false)
	r.p.do(func(ed *view.Editor) { ed.ReplaceText(0, ed.Len(), "changed while view hidden\n"); moved.Store(true) })
	ran = hhWait(3*time.Second, func() bool { return moved.Load() })
	t.Logf("SetHidden(true), then a job + wake: ran %v, frames %d -> %d", ran, n1, r.p.frames.Load())
	r.checkOffScreen(t)
}

// newHColorRig is the rig with a colorClient (snapshot_test.go).
func newHColorRig(t *testing.T, w, h float32, c port.Color) (*View, *colorClient) {
	t.Helper()
	if !hhDisplayOK() {
		t.Skip("no display link (display asleep?): Gio cannot make a view")
	}
	cl := newColorClient(c)
	var win uintptr
	hhOnMain(func() { win = hhWindowNew(float64(w)+40, float64(h)+40) })
	v := NewView(cl, ViewOptions{Parent: win})
	v.SetFrame(10, 10, w, h)
	t.Cleanup(func() {
		v.Close()
		select {
		case <-v.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("view not done 5s after Close")
		}
		hhOnMain(func() { hhWindowClose(win) })
		var vis int
		var active bool
		hhOnMain(func() { vis, active = hhVisibleWindows(), hhAppActive() })
		if vis != 0 || active {
			t.Fatalf("RIG BROKE ITS PROMISE: %d visible windows, app active %v", vis, active)
		}
	})
	if !hhWait(3*time.Second, func() bool { return v.surf.Load() != nil && v.nativeScale.Load() != 0 }) {
		t.Fatalf("rig: the view was not made (Err %v)", v.Err())
	}
	return v, cl
}

// The promise in the hidden window: never drawn by Gio, a state change
// queued for the next frame, and the picture shows it; again after
// another change; and from the main thread (the host's UI thread), which
// must not deadlock.
func TestHiddenSnapshotFresh(t *testing.T) {
	v, cl := newHColorRig(t, 300, 200, red)
	// The platform's word on a window never ordered in: off screen, so
	// Snapshot draws frames of its own (asked off and on the main thread).
	sn := &snapper{v: v, ctx: context.Background()}
	if on, err := sn.onScreen(); on || err != nil {
		t.Fatalf("a never-shown window: on screen %v (%v), want off", on, err)
	}
	var onMain bool
	hhOnMain(func() { onMain, _ = sn.onScreen() })
	if onMain {
		t.Fatal("a never-shown window, asked on the main thread: on screen")
	}
	sc := math.Float32frombits(v.nativeScale.Load())
	size := image.Pt(framePx(300, sc), framePx(200, sc))
	for i, col := range []port.Color{green, blue, red} {
		cl.setColor(col)
		var img *image.RGBA
		var err error
		get := func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			img, err = v.Snapshot(ctx, nil)
		}
		if i == 1 {
			done := make(chan struct{})
			go func() { hhOnMain(get); close(done) }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("Snapshot on the main thread hung")
			}
		} else {
			get()
		}
		if err != nil {
			t.Fatalf("change %d: %v", i, err)
		}
		wantColor(t, img, size, col)
	}
	if n := gioFrames.Load(); n != 0 {
		t.Logf("note: Gio drew %d frames in a window off the screen", n)
	}
	v.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := v.Snapshot(ctx, nil); !errors.Is(err, ErrSnapshotClosed) {
		t.Fatalf("after Close: %v", err)
	}
}

// SetHidden(true) (a host overlay over the pane): the picture is still the
// editor's state, not the overlay.
func TestHiddenSnapshotViewHidden(t *testing.T) {
	v, cl := newHColorRig(t, 200, 100, red)
	v.SetHidden(true)
	cl.setColor(green)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	img, err := v.Snapshot(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	sc := math.Float32frombits(v.nativeScale.Load())
	wantColor(t, img, image.Pt(framePx(200, sc), framePx(100, sc)), green)
}
