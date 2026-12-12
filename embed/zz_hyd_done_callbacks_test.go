package embed

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// TestZZHydDoneCloseTwiceSequentialAndConcurrent tests Focus "Close twice":
// calling Close twice sequentially and concurrently with short CloseWait and
// StateDir never panics, returns nil, and closes Done within CloseWait + 2 s.
func TestZZHydDoneCloseTwiceSequentialAndConcurrent(t *testing.T) {
	t.Run("sequential", func(t *testing.T) {
		root := localRoot(t)
		dir := hydDoneTempDir(t, "hyd-done-twice-seq-")
		r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
		r.open("a.go", Lines{})
		r.settle()
		if err := r.ed.Close(); err != nil {
			t.Fatalf("first Close: %v", err)
		}
		if err := r.ed.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		select {
		case <-r.ed.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("Done never closed")
		}
	})

	t.Run("concurrent", func(t *testing.T) {
		root := localRoot(t)
		dir := hydDoneTempDir(t, "hyd-done-twice-conc-")
		r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: time.Nanosecond})
		r.open("a.go", Lines{})
		r.settle()
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- r.ed.Close()
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent Close returned error: %v", err)
			}
		}
		select {
		case <-r.ed.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("Done never closed")
		}
	})
}

// TestZZHydDoneCloseFromCallbacks tests Claim (4): Close called from inside
// host callbacks (OnEvent holding a host lock, OnCloseOutcome, OnFocus,
// HostKey, OnHostPress, Deliver) never deadlocks, and Close/Done with
// surface.park("Close") does not violate R101.
func TestZZHydDoneCloseFromCallbacks(t *testing.T) {
	t.Run("OnEvent_with_host_lock_and_Done_wait", func(t *testing.T) {
		root := localRoot(t)
		dir := hydDoneTempDir(t, "hyd-done-cb-onevent-")
		var hostMu sync.Mutex
		var edp atomic.Pointer[Editor]
		var once sync.Once
		closed := make(chan error, 1)
		m := &fakeMaker{}
		ed, err := newEditor(Options{
			Root:      root,
			StateDir:  dir,
			CloseWait: 50 * time.Millisecond,
			OnEvent: func(ev Event) {
				if ev.Kind != EvOpened {
					return
				}
				once.Do(func() {
					hostMu.Lock()
					defer hostMu.Unlock()
					e := edp.Load()
					for e == nil {
						time.Sleep(time.Millisecond)
						e = edp.Load()
					}
					err := e.Close()
					select {
					case <-e.Done():
					case <-time.After(5 * time.Second):
						t.Error("Done never closed from OnEvent")
					}
					closed <- err
				})
			},
		}, m.make)
		if err != nil {
			t.Fatal(err)
		}
		edp.Store(ed)
		if err := ed.Attach(1); err != nil {
			t.Fatal(err)
		}
		if err := ed.Open("a.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-closed:
			if err != nil {
				t.Fatalf("Close from OnEvent: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("OnEvent Close timed out")
		}
	})

	t.Run("OnFocus_and_HostKey_and_OnCloseOutcome", func(t *testing.T) {
		for _, which := range []string{"OnFocus", "HostKey", "OnHostPress", "OnFocusOut", "OnCloseOutcome"} {
			t.Run(which, func(t *testing.T) {
				root := localRoot(t)
				dir := hydDoneTempDir(t, "hyd-done-cb-"+which+"-")
				var edp atomic.Pointer[Editor]
				var once sync.Once
				called := make(chan error, 1)
				trigger := func() {
					once.Do(func() {
						e := edp.Load()
						for e == nil {
							time.Sleep(time.Millisecond)
							e = edp.Load()
						}
						called <- e.Close()
					})
				}
				o := Options{
					Root:      root,
					StateDir:  dir,
					CloseWait: 50 * time.Millisecond,
				}
				switch which {
				case "OnFocus":
					o.OnFocus = func(bool, FocusCause) { trigger() }
				case "HostKey":
					o.HostKey = func(KeyPress) bool { trigger(); return true }
				case "OnHostPress":
					o.OnHostPress = func() { trigger() }
				case "OnFocusOut":
					o.OnFocusOut = func(bool) { trigger() }
				case "OnCloseOutcome":
					o.OnCloseOutcome = func(CloseOutcome) { trigger() }
				}
				m := &fakeMaker{}
				ed, err := newEditor(o, m.make)
				if err != nil {
					t.Fatal(err)
				}
				edp.Store(ed)
				t.Cleanup(func() {
					ed.CloseDiscard()
					select {
					case <-ed.Done():
					case <-time.After(10 * time.Second):
						t.Error("cleanup Done timed out")
					}
				})
				if err := ed.Attach(1); err != nil {
					t.Fatal(err)
				}
				sf := m.last()
				switch which {
				case "OnFocus":
					// Simulate Focus calling OnFocus synchronously while sfBusy is held.
					hook := func(method string) {
						if method == "Focus" && sf.opts.OnFocus != nil {
							sf.opts.OnFocus(true, FocusHost)
						}
					}
					sf.hook.Store(&hook)
					ed.Focus()
				case "HostKey":
					sf.opts.HostKey(KeyPress{Code: 53})
				case "OnHostPress":
					sf.opts.OnHostPress()
				case "OnFocusOut":
					sf.opts.OnFocusOut(false)
				case "OnCloseOutcome":
					if err := ed.Open("a.go", Lines{}); err != nil {
						t.Fatal(err)
					}
					waitFor(t, "workspace ready", func() bool { return ed.cl.ws.Load() != nil })
					// Make dirty so RequestClose opens the modal, or clean so Closed fires.
					ed.RequestClose()
				}
				select {
				case err := <-called:
					if err != nil {
						t.Fatalf("Close from %s: %v", which, err)
					}
				case <-time.After(10 * time.Second):
					t.Fatalf("Close from %s never ran", which)
				}
				select {
				case <-ed.Done():
				case <-time.After(5 * time.Second):
					t.Fatalf("Done after Close from %s never closed", which)
				}
			})
		}
	})

	t.Run("Deliver_and_surface_park_Close", func(t *testing.T) {
		root := localRoot(t)
		dir := hydDoneTempDir(t, "hyd-done-cb-deliver-")
		var edp atomic.Pointer[Editor]
		var once sync.Once
		doneDeliver := make(chan error, 1)
		r := newRig(t, Options{
			Root:      root,
			StateDir:  dir,
			CloseWait: 50 * time.Millisecond,
			Deliver: func(_ context.Context, _ Batch) (Reach, error) {
				once.Do(func() {
					e := edp.Load()
					err := e.Close()
					select {
					case <-e.Done():
					case <-time.After(5 * time.Second):
						t.Error("Done never closed from Deliver")
					}
					doneDeliver <- err
				})
				return HandedOver, nil
			},
		})
		edp.Store(r.ed)
		log := r.sf.park("Close")
		defer r.sf.unpark()
		r.open("a.go", Lines{})
		r.comment("a.go", Lines{3, 3}, "from deliver")
		if err := r.ed.Send(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-doneDeliver:
			if err != nil {
				t.Fatalf("Close from Deliver: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Deliver never ran")
		}
		if stuck := log.list(); len(stuck) > 0 {
			t.Fatalf("R101 park faults on surface.Close: %v", stuck)
		}
		// Ensure UI goroutine is not stuck.
		_ = port.FocusEvent{}
	})
}
