package embed

import (
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Editor.Look is the look the view paints with: none before one is set,
// Options.Look resolved (an unset canvas is the variant's default), a later
// SetLook at once, and not changed by a SetLook after Close.
func TestLookIsWhatTheViewPaints(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	if _, ok := r.ed.Look(); ok {
		t.Fatal("Look reports a look before any was set")
	}
	r.ed.SetLook(view.Theme{Light: true})
	l, ok := r.ed.Look()
	if !ok || l.Canvas != view.DefaultTheme(false).Canvas {
		t.Fatalf("Look after SetLook(light, no canvas) = %08x, %v; want the light default %08x", uint32(l.Canvas), ok, uint32(view.DefaultTheme(false).Canvas))
	}

	given := view.Theme{Canvas: 0x112233ff}
	r2 := newRig(t, Options{Root: localRoot(t), Look: &given})
	if l, ok := r2.ed.Look(); !ok || l.Canvas != 0x112233ff {
		t.Fatalf("Look after New with Options.Look = %08x, %v", uint32(l.Canvas), ok)
	}
	r2.ed.SetLook(view.Theme{Canvas: 0xaabbccff})
	if l, _ := r2.ed.Look(); l.Canvas != 0xaabbccff {
		t.Fatalf("Look after SetLook = %08x, want aabbccff", uint32(l.Canvas))
	}
	// Close drops the queued job (no Open: no workspace): Look keeps the
	// last look taken, never taken back (the front's ruling, 2026-11-27); a
	// SetLook after Close is not taken.
	r2.ed.CloseDiscard()
	<-r2.ed.Done()
	if l, _ := r2.ed.Look(); l.Canvas != 0xaabbccff {
		t.Fatalf("Look after Close = %08x, want the last look taken, aabbccff", uint32(l.Canvas))
	}
	r2.ed.SetLook(view.Theme{Canvas: 0x445566ff})
	if l, _ := r2.ed.Look(); l.Canvas != 0xaabbccff {
		t.Fatalf("SetLook after Close changed Look to %08x", uint32(l.Canvas))
	}

	// With a workspace: a SetLook whose job ran stays after Close.
	r3 := newRig(t, Options{Root: localRoot(t), Look: &given})
	r3.open("a.go", Lines{})
	r3.ed.SetLook(view.Theme{Canvas: 0xaabbccff})
	var got port.Color
	waitFor(t, "the workspace takes the look", func() bool {
		r3.sf.on(func(port.Client, port.Host) { got = r3.ed.cl.ws.Load().Theme().Canvas })
		return got == 0xaabbccff
	})
	r3.ed.CloseDiscard()
	<-r3.ed.Done()
	if l, _ := r3.ed.Look(); l.Canvas != 0xaabbccff {
		t.Fatalf("Look after Close = %08x, want the one the view took, aabbccff", uint32(l.Canvas))
	}
}

// SetLook from several goroutines at once: the look Look reports at the
// end is the one the workspace took last (the job, the store and EvLook
// are ordered together under lookMu).
func TestLookAgreesWithViewUnderConcurrentSetLook(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	for round := 0; round < 20; round++ {
		var wg sync.WaitGroup
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := 0; i < 20; i++ {
					r.ed.SetLook(view.Theme{Canvas: port.Color(0x10000000*uint32(g+1)) | port.Color(i)<<8 | 0xff})
				}
			}(g)
		}
		wg.Wait()
		want, _ := r.ed.Look()
		var got port.Color
		waitFor(t, "the workspace takes the last look", func() bool {
			r.sf.on(func(port.Client, port.Host) { got = r.ed.cl.ws.Load().Theme().Canvas })
			return got == want.Canvas
		})
	}
}

// fillCanvas records the colours filled.
type fillCanvas struct {
	testCanvas
	fills []port.Color
}

func (c *fillCanvas) Fill(_ port.Rect, col port.Color) { c.fills = append(c.fills, col) }

// Before the first Open makes the workspace the view fills with the look's
// canvas (what a pane around it paints), not a fixed dark colour.
func TestViewBeforeWorkspaceFillsLookCanvas(t *testing.T) {
	given := view.Theme{Canvas: 0x112233ff}
	r := newRig(t, Options{Root: localRoot(t), Look: &given})
	r.ed.SetLook(view.Theme{Light: true})
	want := view.DefaultTheme(false).Canvas
	cv := &fillCanvas{}
	r.sf.on(func(cl port.Client, h port.Host) {
		cl.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 80, Y: 60}, Scale: 1}, cv, testShaper{W: 8})
	})
	if r.ed.cl.ws.Load() != nil {
		t.Skip("the rig made a workspace before any Open")
	}
	if len(cv.fills) != 1 || cv.fills[0] != want {
		t.Fatalf("fills before the workspace %08x, want one of the look's canvas %08x", cv.fills, uint32(want))
	}
}
