//go:build linux && !android && giosurface_xtest

package giosurface

// Review 4 of the X11 embedded view: the fixes to review 3 (c5911c3), read
// at 5aa792d. Helpers are those of reviews 1 to 3. Run inside the Linux
// guest, from the tree's root:
//
//	testrig/vm/embed.sh -c nowm,wm 'go test -tags "nowayland giosurface_xtest" -count=1 -run ZZLinuxReview4 -v ./backend/giosurface'
//
// The tests named ...Sound pass: they record what was attacked and held.
// The X helpers' connections (zt, z3) were opened before Xlib was made
// thread-safe: each is used by one goroutine at a time here.

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// The server grab of dtx_take / dtx_give (view_linux.c) under load: two
// views of one host window asked for the keyboard and to give it up from
// several goroutines, while another client moves the focus between the
// host's window and another top-level as fast as it can, and views are made
// and closed beside them. Looked for: the grab left on the server (no path
// in the two functions returns between XGrabServer and XUngrabServer, and
// nothing in between calls into Go, takes view_linux.c's mutex or touches
// Gio's or the host toolkit's connection: read, and here run), a round trip
// of an unrelated client kept waiting, a view that does not end.
func TestZZLinuxReview4GrabUnderLoadSound(t *testing.T) {
	loadbudget.Watch(t)
	z3NeedFocusMoves(t)
	other := ztWindow(900, 60, 200, 200)
	defer ztDestroy(other)
	host := zHost(t, 40, 60)
	defer ztDestroy(host)
	a := zNew(t, host, 20, 20, 300, 200)
	b := zNew(t, host, 340, 20, 300, 200)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	run := func(f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					f()
				}
			}
		}()
	}
	i := 0
	run(func() { // the host's calls
		switch i++; i % 4 {
		case 0:
			a.Focus()
		case 1:
			b.Focus()
		case 2:
			a.Blur()
		case 3:
			b.Blur()
		}
		time.Sleep(300 * time.Microsecond)
	})
	run(func() { a.Focus(); b.Blur(); time.Sleep(700 * time.Microsecond) })
	run(func() { // a window manager, or the person, moving the focus about (z3's connection)
		z3Focus2(host, other)
		time.Sleep(200 * time.Microsecond)
		z3Focus(host)
		time.Sleep(200 * time.Microsecond)
	})
	var worst atomic.Int64
	run(func() { // an unrelated client's round trips (zt's connection)
		t0 := time.Now()
		ztFocus()
		if d := int64(time.Since(t0)); d > worst.Load() {
			worst.Store(d)
		}
		time.Sleep(time.Millisecond)
	})
	// Views made and closed beside the storm (their ends forget entries
	// and first responders while the others are taken and given).
	for range 6 {
		ed := zNewNoWait(host)
		time.Sleep(150 * time.Millisecond)
		ed.Close()
		select {
		case <-ed.Done():
		case <-time.After(10 * time.Second):
			t.Errorf("a view made and closed during the storm did not end within 10 s")
		}
	}
	time.Sleep(2 * time.Second)
	close(stop)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("the storm's goroutines did not return within 10 s: a call is stuck (server grabbed?)")
	}
	if d := time.Duration(worst.Load()); d > loadbudget.Budget(time.Second) {
		t.Errorf("an unrelated client's round trip took %v during the storm: the server was kept grabbed", d)
	} else {
		t.Logf("worst round trip of an unrelated client during the storm: %v", d)
	}
	// Afterwards the views still answer.
	a.Blur()
	b.Blur()
	z3Focus(host)
	time.Sleep(300 * time.Millisecond)
	a.Focus()
	if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Errorf("after the storm Focus does not give view A the keyboard: X focus %s, Focused %v", zName(ztFocus(), host, a, b), a.Focused())
	}
	zClose(t, a, b)
}

// zNewNoWait makes a view in parent and does not wait for it.
func zNewNoWait(parent uintptr) *View {
	ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	v := NewView(&zprobe{Editor: ed}, ViewOptions{Parent: parent})
	v.SetFrame(20, 240, 300, 200)
	v.Focus()
	return v
}

// The README's promise for a window manager that puts the focus back on the
// host's window whenever the view takes it (wlroots' did, with views made at
// the root): "more than ten times in a second" and the view gives up being
// first responder. Review 3's fix added a second retake, uncounted
// (dtxGoHeld -> take, beside focusIn -> bounced -> take): this checks the
// fight still ends.
func TestZZLinuxReview4FocusFightStillEndsSound(t *testing.T) {
	z3NeedFocusMoves(t)
	host := zHost(t, 40, 60)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	a.Focus()
	if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("Focus: X focus %s", zName(ztFocus(), host, a))
	}
	win := a.win()
	stop := make(chan struct{})
	var backs atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // the window manager: zt and z3 are this goroutine's while it runs
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if ztFocus() == win {
				z3Focus(host)
				backs.Add(1)
			} else {
				time.Sleep(100 * time.Microsecond)
			}
		}
	}()
	time.Sleep(4 * time.Second)
	n0 := backs.Load()
	time.Sleep(time.Second)
	n1 := backs.Load()
	close(stop)
	wg.Wait()
	if n1 != n0 {
		t.Errorf("the view still fights a window manager that takes the focus back each time: %d takes in all, %d in the fifth second; want it to give up (README: more than ten times in a second)", n1, n1-n0)
	} else {
		t.Logf("the view gave up after %d takes", n1)
	}
	if zWait(2*time.Second, func() bool { return !a.Focused() }); a.Focused() {
		t.Errorf("after the fight Focused() is true with the X focus at %s", zName(ztFocus(), host, a))
	}
}
