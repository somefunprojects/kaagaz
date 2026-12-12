package giosurface

// The wake gate (wakegate.go) against a model of Gio v0.10.3's macOS
// event loop: one FIFO main queue; Window.Invalidate from a goroutine
// queues a wakeup block on it; a wakeup block run after the DestroyEvent
// waits for a loop that has returned (deliverEvent): the main thread hangs.
// No display.

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// gioModel: the main queue, the loop that reads until the DestroyEvent,
// and Window.Invalidate, which can be held between its check and its
// queueing (an invalidate under way while the main thread lets go).
type gioModel struct {
	mu        sync.Mutex
	main      []func()    // never blocks a sender (dispatch_async)
	destroyed atomic.Bool // the DestroyEvent was delivered: nobody reads
	hung      atomic.Bool // a wakeup ran after it
	hold      chan struct{}
	inside    chan struct{}
}

func newGioModel() *gioModel {
	return &gioModel{hold: make(chan struct{}), inside: make(chan struct{}, 1)}
}

func (m *gioModel) post(f func()) {
	m.mu.Lock()
	m.main = append(m.main, f)
	m.mu.Unlock()
}

// invalidate is Window.Invalidate from a goroutine: may it (the window is
// alive)? then, later, the wakeup block on the main queue.
func (m *gioModel) invalidate() {
	if m.destroyed.Load() {
		return // mayInvalidate is false after the DestroyEvent
	}
	m.inside <- struct{}{}
	<-m.hold
	m.post(func() {
		if m.destroyed.Load() {
			m.hung.Store(true) // Gio: deliverEvent waits for ever
		}
	})
}

// runMain runs the main queue's blocks until it is empty.
func (m *gioModel) runMain() {
	for {
		m.mu.Lock()
		if len(m.main) == 0 {
			m.mu.Unlock()
			return
		}
		f := m.main[0]
		m.main = m.main[1:]
		m.mu.Unlock()
		f()
	}
}

// letGo is the main thread dropping the GioView: dtvLetGo's order (close
// the gate, then the drop in a later block), or the old one (at once).
func (m *gioModel) letGo(g *wakeGate) {
	if g != nil {
		g.close()
	}
	m.post(func() { m.destroyed.Store(true) })
}

// An Invalidate under way while the view is let go of: its wakeup must run
// before the DestroyEvent. Without the gate (the old order) it ran after:
// the hang of guest display runs 2 and 6.
func TestWakeGateInvalidateUnderWayAtLetGo(t *testing.T) {
	loadbudget.Watch(t) // the "not yet returned" wait below is a budget (scripts/check.serial)
	for _, gated := range []bool{true, false} {
		m := newGioModel()
		var g *wakeGate
		if gated {
			g = newWakeGate()
		}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			if g != nil {
				g.do(m.invalidate)
			} else {
				m.invalidate()
			}
		}()
		<-m.inside // the Invalidate passed Gio's check
		closed := make(chan struct{})
		go func() { m.letGo(g); close(closed) }()
		if gated {
			select {
			case <-closed:
				t.Fatal("close returned while an Invalidate was under way")
			case <-time.After(loadbudget.Budget(50 * time.Millisecond)):
			}
		} else {
			<-closed
		}
		close(m.hold)
		wg.Wait()
		<-closed
		m.runMain()
		if gated && m.hung.Load() {
			t.Fatal("a wakeup ran after the DestroyEvent with the gate: the main thread would hang")
		}
		if !gated && !m.hung.Load() {
			t.Fatal("the model does not show the hang without the gate (it must, or it tests nothing)")
		}
	}
}

// After close, nothing starts; many wakes racing close never leave a
// wakeup behind the drop.
func TestWakeGateClosedStartsNothing(t *testing.T) {
	for range 200 {
		m := newGioModel()
		close(m.hold)
		m.inside = make(chan struct{}, 1<<20)
		g := newWakeGate()
		var wg sync.WaitGroup
		stop := make(chan struct{})
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					g.do(m.invalidate)
				}
			}()
		}
		time.Sleep(100 * time.Microsecond)
		m.letGo(g)
		close(stop)
		wg.Wait()
		m.runMain()
		if m.hung.Load() {
			t.Fatal("a wakeup ran after the DestroyEvent")
		}
		if g.do(func() { t.Fatal("ran after close") }) {
			t.Fatal("do reported a call after close")
		}
	}
}

// quiesceView closes the gate registered for a view id, and an unknown id
// is no error.
func TestQuiesceViewClosesItsGate(t *testing.T) {
	g := newWakeGate()
	wakeGates.Store(uint64(1<<60), g)
	defer wakeGates.Delete(uint64(1 << 60))
	quiesceView(uint64(1<<60 + 1))
	if !g.do(func() {}) {
		t.Fatal("another view's quiesce closed this gate")
	}
	quiesceView(uint64(1 << 60))
	if g.do(func() {}) {
		t.Fatal("the gate is open after quiesceView")
	}
}
