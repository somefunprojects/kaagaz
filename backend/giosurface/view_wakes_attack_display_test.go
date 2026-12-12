//go:build darwin && !ios && giosurface_display

package giosurface

// The wake gate's attack cases (wakegate.go), each against the real Gio
// view: many views ending at once, a view that ends before it is ever
// shown, Close twice, timed wakes (InvalidateAt) that fall due after the
// view ended. Each must end the view and leave the main thread running.
// Needs a display:
//
//	go test -tags giosurface_display -run 'TestView.*Woken|TestViewEndsWhileTimed' -v ./backend/giosurface

import (
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// mainRunsWithin: the main thread runs a block within d.
func mainRunsWithin(d time.Duration) bool {
	ch := make(chan struct{})
	postMain(func() { close(ch) })
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

// wakeStorm: n goroutines wake every view of vs (a SetScale each, a wake
// from a goroutine of its own) until the returned stop is called.
func wakeStorm(vs []*View, n int) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	for k := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := float32(1 + k%2)
			for {
				select {
				case <-done:
					return
				default:
				}
				for _, v := range vs {
					v.SetScale(s)
				}
				s = 3 - s
				time.Sleep(50 * time.Microsecond)
			}
		}()
	}
	return func() { close(done); wg.Wait() }
}

// timedProbe asks for a frame a little later at every frame: the client's
// InvalidateAt (a blink, an animation) always has one due.
type timedProbe struct {
	*dprobe
	after time.Duration
}

func (p *timedProbe) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	p.dprobe.Frame(h, f, c, s)
	h.InvalidateAt(f.Now.Add(p.after))
}

func needDisplay(t *testing.T) {
	t.Helper()
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): the wakes test was NOT run")
	}
}

// allDone: every view of vs is Done within d.
func allDone(vs []*View, d time.Duration) (n int) {
	end := time.After(d)
	for _, v := range vs {
		select {
		case <-v.Done():
			n++
		case <-end:
			return n
		}
	}
	return n
}

// Thirty views in one window end at once while four goroutines wake all
// of them and each asks for timed frames: half the rounds each view is
// closed (twice, from goroutines of their own), half the window closes.
func TestViewsEndAtOnceWhileWoken(t *testing.T) {
	needDisplay(t)
	const sec = time.Second
	host := &hostSide{focus: map[string][]bool{}}
	for round := range 4 {
		var win uintptr
		onMainWait(func() { win = dthWindowNew(900, 660) })
		var vs []*View
		var ps []*timedProbe
		for i := range 30 {
			p := &timedProbe{dprobe: newProbe("M"), after: time.Duration(1+i%3) * time.Millisecond}
			v := NewView(p, host.options("M", win))
			v.SetFrame(float32(i%6*150), float32(i/6*130), 150, 130)
			vs, ps = append(vs, v), append(ps, p)
		}
		for i, p := range ps {
			if !waitFor(10*sec, func() bool { return p.snap().frames > 0 }) {
				t.Fatalf("round %d: view %d drew no frame, err %v", round, i, vs[i].Err())
			}
		}
		stop := wakeStorm(vs, 4)
		time.Sleep(time.Duration(5+round*3) * time.Millisecond)
		parent := round%2 == 1
		if parent {
			postMain(func() { dthWindowClose(win) })
		} else {
			var wg sync.WaitGroup
			for _, v := range vs {
				wg.Add(2)
				go func() { defer wg.Done(); v.Close() }()
				go func() { defer wg.Done(); v.Close() }()
			}
			wg.Wait()
		}
		n := allDone(vs, 10*sec)
		time.Sleep(20 * time.Millisecond) // wakes go on after the end too
		stop()
		if !mainRunsWithin(5 * sec) {
			t.Fatalf("round %d (parent closed %v): the main thread hangs after the views ended", round, parent)
		}
		if n != len(vs) {
			t.Fatalf("round %d (parent closed %v): %d of %d views Done", round, parent, n, len(vs))
		}
		if !parent {
			onMainWait(func() { dthWindowClose(win) })
		}
	}
}

// A view closed (twice) or whose window closes before it was ever shown,
// while goroutines wake it from the start: the never-wanted GioView
// (dtvTake) is let go of through the gate too.
func TestViewNeverShownEndsWhileWoken(t *testing.T) {
	needDisplay(t)
	const sec = time.Second
	host := &hostSide{focus: map[string][]bool{}}
	for i := range 40 {
		var win uintptr
		onMainWait(func() { win = dthWindowNew(400, 300) })
		p := newProbe("N")
		v := NewView(p, host.options("N", win))
		stop := wakeStorm([]*View{v}, 4)
		time.Sleep(time.Duration(i%5) * 400 * time.Microsecond)
		parent := i%3 == 2
		if parent {
			postMain(func() { dthWindowClose(win) })
		} else {
			v.Close()
			v.Close()
		}
		n := allDone([]*View{v}, 5*sec)
		time.Sleep(20 * time.Millisecond)
		stop()
		if !mainRunsWithin(5 * sec) {
			t.Fatalf("round %d (parent closed %v): the main thread hangs after the view ended", i, parent)
		}
		if n != 1 {
			t.Fatalf("round %d (parent closed %v): Done never came, err %v", i, parent, v.Err())
		}
		if !parent {
			onMainWait(func() { dthWindowClose(win) })
		}
	}
}

// Timed wakes only: the client asks InvalidateAt at every frame, so one is
// always due within a few milliseconds when the view ends, and fires
// after it. Then a view that lives on still blinks: its timed frames keep
// coming (no wake is lost while the view is alive).
func TestViewEndsWhileTimedWakes(t *testing.T) {
	needDisplay(t)
	const sec = time.Second
	host := &hostSide{focus: map[string][]bool{}}
	for i := range 30 {
		var win uintptr
		onMainWait(func() { win = dthWindowNew(500, 400) })
		p := &timedProbe{dprobe: newProbe("T"), after: time.Duration(1+i%4) * time.Millisecond}
		v := NewView(p, host.options("T", win))
		v.SetFrame(0, 0, 500, 400)
		if !waitFor(5*sec, func() bool { return p.snap().frames > 0 }) {
			t.Fatalf("round %d: no frame, err %v", i, v.Err())
		}
		time.Sleep(time.Duration(3+i%7) * time.Millisecond)
		parent := i%3 == 2
		if parent {
			postMain(func() { dthWindowClose(win) })
		} else {
			v.Close()
		}
		n := allDone([]*View{v}, 5*sec)
		time.Sleep(20 * time.Millisecond) // the timed wakes asked before the end fall due
		if !mainRunsWithin(5 * sec) {
			t.Fatalf("round %d (parent closed %v): the main thread hangs after the view ended", i, parent)
		}
		if n != 1 {
			t.Fatalf("round %d (parent closed %v): Done never came, err %v", i, parent, v.Err())
		}
		if !parent {
			onMainWait(func() { dthWindowClose(win) })
		}
	}

	// Alive: timed frames keep coming with nothing else waking the view.
	var win uintptr
	onMainWait(func() { win = dthWindowNew(500, 400) })
	defer onMainWait(func() { dthWindowClose(win) })
	p := &timedProbe{dprobe: newProbe("L"), after: 20 * time.Millisecond}
	v := NewView(p, host.options("L", win))
	defer v.Close()
	v.SetFrame(0, 0, 500, 400)
	if !waitFor(5*sec, func() bool { return p.snap().frames > 0 }) {
		t.Fatalf("no frame, err %v", v.Err())
	}
	f0 := p.snap().frames
	time.Sleep(500 * time.Millisecond)
	if got := p.snap().frames - f0; got < 5 {
		t.Fatalf("a live view's timed wakes: %d frames in 500 ms at one asked every 20 ms (want 5 or more)", got)
	}
}
