//go:build darwin && !ios && giosurface_display

package giosurface

// Wakes from other goroutines while a view ends (Close, or its parent
// window closing) must never leave Gio a wakeup to deliver after the
// view's loop has returned: Gio's main thread would wait for that loop for
// good (wakegate.go). Needs a display:
//
//	go test -tags giosurface_display -run TestViewEndsWhileWoken -v ./backend/giosurface

import (
	"sync"
	"testing"
	"time"
)

func TestViewEndsWhileWoken(t *testing.T) {
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): the wakes test was NOT run")
	}
	const sec = time.Second
	// mainAlive: the main thread runs a block within d.
	mainAlive := func(d time.Duration) bool {
		ch := make(chan struct{})
		postMain(func() { close(ch) })
		select {
		case <-ch:
			return true
		case <-time.After(d):
			return false
		}
	}
	host := &hostSide{focus: map[string][]bool{}}
	for i := range 30 {
		var win uintptr
		onMainWait(func() { win = dthWindowNew(500, 400) })
		p := newProbe("W")
		v := NewView(p, host.options("W", win))
		v.SetFrame(0, 0, 500, 400)
		if !waitFor(5*sec, func() bool { return p.snap().frames > 0 }) {
			t.Fatalf("round %d: no frame, err %v", i, v.Err())
		}
		stop := make(chan struct{})
		var wg sync.WaitGroup
		for k := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s := float32(1 + k%2)
				for {
					select {
					case <-stop:
						return
					default:
					}
					v.SetScale(s) // each change is a wake from a goroutine of its own
					s = 3 - s
					time.Sleep(50 * time.Microsecond)
				}
			}()
		}
		time.Sleep(time.Duration(5+i%7) * time.Millisecond)
		parent := i%3 == 2
		if parent {
			onMainWait(func() { dthWindowClose(win) })
		} else {
			v.Close()
		}
		var done bool
		select {
		case <-v.Done():
			done = true
		case <-time.After(5 * sec):
		}
		// Wakes go on after the end too.
		time.Sleep(20 * time.Millisecond)
		close(stop)
		wg.Wait()
		if !mainAlive(5 * sec) {
			t.Fatalf("round %d (parent closed %v): the main thread hangs after the view ended", i, parent)
		}
		if !done {
			t.Fatalf("round %d (parent closed %v): Done never came, err %v", i, parent, v.Err())
		}
		if !parent {
			onMainWait(func() { dthWindowClose(win) })
		}
	}
}
