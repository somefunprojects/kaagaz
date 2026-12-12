package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
	"github.com/somefunprojects/kaagaz/embed"
	fyneembed "github.com/somefunprojects/kaagaz/embed/fyne"
)

// closeWoken is the owner's freeze, host-shaped: an editor let go of (its
// pane closed, closed twice, put to sleep, or its window closed) while its
// view is being redrawn from other goroutines (its cursor blinking, an
// agent's edits on disk merged in, reveals that scroll) must end, and the
// host's main thread must keep running. Before the wake gate
// (backend/giosurface/wakegate.go) a Gio wakeup run after the view's
// DestroyEvent hung the main thread for good.
//
// MINIHARNESS_SELFTEST_ONLY=closewoken runs only this check (after the
// first view is attached); MINIHARNESS_CLOSEWOKEN_ROUNDS sets the rounds.
const closeWokenFile = "woken.txt"

func closeWokenRounds(def int) int {
	if n, err := strconv.Atoi(os.Getenv("MINIHARNESS_CLOSEWOKEN_ROUNDS")); err == nil && n > 0 {
		return n
	}
	return def
}

// mainAlive: Fyne's main thread runs a call within d.
func mainAlive(d time.Duration) bool {
	ch := make(chan struct{})
	fyne.Do(func() { close(ch) })
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

// onMainWithin runs f on the main thread; false if it has not returned in
// d (a hang: the caller must not wait on the main thread again).
func onMainWithin(d time.Duration, f func()) bool {
	ch := make(chan struct{})
	fyne.Do(func() { f(); close(ch) })
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

func nsOf(w fyne.Window) (ns uintptr) {
	main0(func() {
		w.(driver.NativeWindow).RunNative(func(ctx any) {
			switch c := ctx.(type) {
			case driver.MacWindowContext:
				ns = c.NSWindow
			case driver.X11WindowContext:
				ns = c.WindowHandle
			}
		})
	})
	return ns
}

// hung reports the main thread hung and ends the process: nothing after
// may wait on it.
func (s *selfTest) hung(name, detail string) {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	fmt.Printf("FAIL %-26s %s; goroutines:\n%s\nSELFTEST hung\n", name, detail, buf)
	if s.tmp != "" {
		os.RemoveAll(s.tmp)
	}
	os.Exit(1)
}

func (s *selfTest) closeWoken(rounds int) {
	path := filepath.Join(s.root, closeWokenFile)
	write := func(n int) {
		var b strings.Builder
		for i := range 300 {
			fmt.Fprintf(&b, "line %d of version %d: an agent's edit\n", i, n)
		}
		_ = os.WriteFile(path, []byte(b.String()), 0o644)
	}
	write(0)
	ends := []string{"close", "window closes", "sleep then close", "close twice"}
	failed := 0
	for i := range rounds {
		how := i % len(ends)
		name := fmt.Sprintf("close woken %d (%s)", i, ends[how])
		// A round takes about a second; one stuck for 30 s waits on a main
		// thread that hangs (a wait on it below has no bound of its own).
		deadline := time.AfterFunc(30*time.Second, func() {
			s.hung(name, fmt.Sprintf("the round did not finish in 30 s; main thread runs a call within 2 s: %v", mainAlive(2*time.Second)))
		})
		win := s.win
		if how == 1 {
			main0(func() {
				win = s.app.NewWindow("closewoken")
				win.Resize(fyne.NewSize(500, 400))
			})
		}
		p, err := fyneembed.New(win, embed.Options{Root: s.root}, fyneembed.Options{})
		if err != nil {
			s.check(name, false, "new pane: %v", err)
			failed++
			deadline.Stop()
			continue
		}
		ns := s.ns
		if how == 1 {
			main0(func() { win.SetContent(p); win.Show() })
			ns = nsOf(win)
		} else {
			main0(func() {
				s.split.Trailing = container.NewVSplit(s.pane, p)
				s.split.Refresh()
			})
		}
		want := 2
		if how == 1 {
			want = 1
		}
		if !waitFor(5*time.Second, func() bool { var n int; main0(func() { n = len(synth.Views(ns)) }); return n == want }) {
			s.check(name, false, "the view never attached, editor err %v", p.Editor().Err())
			failed++
			p.CloseDiscard()
			deadline.Stop()
			continue
		}
		ed := p.Editor()
		_ = ed.Open(path, embed.Lines{})
		main0(func() { win.Canvas().Focus(p) }) // its cursor blinks
		waitFor(2*time.Second, func() bool { return ed.State().Path == closeWokenFile })

		// The redraws in flight: an agent's edits merged in, and reveals.
		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(4)
		go func() {
			defer wg.Done()
			for n := 1; ; n++ {
				select {
				case <-stop:
					return
				default:
				}
				write(n)
				_ = ed.FileChanged(path)
				time.Sleep(2 * time.Millisecond)
			}
		}()
		for k := range 3 {
			go func() {
				defer wg.Done()
				for n := k; ; n += 7 {
					select {
					case <-stop:
						return
					default:
					}
					l := 1 + n%280
					_ = ed.Reveal(closeWokenFile, embed.Lines{From: l, To: l})
					time.Sleep(300 * time.Microsecond)
				}
			}()
		}
		time.Sleep(time.Duration(40+i%9*7) * time.Millisecond)

		var cerr error
		switch how {
		case 0:
			if err := p.Close(); err != nil {
				cerr = err
			}
		case 1:
			// The view ends with its window (the parent gone); the editor
			// outlives it by design (R95: it holds the person's edits) until
			// the host closes it, as a host does after its window closed.
			if !onMainWithin(5*time.Second, func() { win.Close() }) {
				s.hung(name, "the window's close never returned: the main thread hangs")
			}
			if !mainAlive(5 * time.Second) {
				s.hung(name, "the main thread hangs after the window closed")
			}
			if err := p.Close(); err != nil {
				cerr = err
			}
		case 2:
			if err := p.Sleep(); err != nil {
				if err := p.Close(); err != nil {
					cerr = err
				}
			}
		case 3:
			var e1, e2 error
			var cw sync.WaitGroup
			cw.Add(2)
			go func() { defer cw.Done(); e1 = p.Close() }()
			go func() { defer cw.Done(); e2 = p.Close() }()
			cw.Wait()
			if e1 != nil {
				cerr = e1
			} else {
				cerr = e2
			}
		}
		// R95: the editor's file stays clean (an agent's edits are merged
		// into a clean buffer), so a refused Close is a failure of the
		// round; the editor is then discarded so the next round starts clean.
		if cerr != nil {
			p.CloseDiscard()
		}
		var done bool
		select {
		case <-ed.Done():
			done = true
		case <-time.After(5 * time.Second):
		}
		time.Sleep(20 * time.Millisecond) // the redraws go on after the end too
		close(stop)
		wg.Wait()
		if !mainAlive(5 * time.Second) {
			s.hung(name, "the main thread hangs after the editor was let go of")
		}
		if how != 1 {
			main0(func() {
				s.split.Trailing = s.pane
				s.split.Refresh()
			})
		}
		deadline.Stop()
		ok := cerr == nil && done && waitFor(3*time.Second, func() bool { return len(s.views()) == 1 })
		if !ok {
			failed++
		}
		if !ok || i == rounds-1 {
			s.check(name, ok, "done %v, close %v, views here %d (of %d rounds, %d failed)", done, cerr, len(s.views()), rounds, failed)
		}
	}
	_ = os.Remove(path)
}
