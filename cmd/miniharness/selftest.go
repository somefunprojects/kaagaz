package main

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver"
	"fyne.io/fyne/v2/widget"
	terminal "github.com/fyne-io/terminal"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
	"github.com/somefunprojects/kaagaz/embed"
	fyneembed "github.com/somefunprojects/kaagaz/embed/fyne"
)

// selfTest drives the embedding from inside the process: real views, real
// (synthesized) clicks and keys through the window's event queue. It prints
// PASS or FAIL per check and quits the app; main exits non-zero on a FAIL.
// First the milestone (milestone.go), then the embedding checks.
type selfTest struct {
	rec     *recorder
	tmp     string // the temporary repository, removed by main
	file    string // the file to open (absolute)
	started chan struct{}
	tty     *host.Terminal

	app     fyne.App
	win     fyne.Window
	split   *container.Split
	term    *terminal.Terminal
	pane    *fyneembed.Pane
	capture *widget.Check // the "Editor keys" check
	root    string
	ctl     host.Control // the terminal's socket (tourBack dials it as kgz does)
	quit    func()

	failures int
	palette  atomic.Int32 // the host's Cmd-K handler ran
	ns       uintptr      // the host window: NSWindow* on macOS, the X11 window id on Linux
}

func (s *selfTest) check(name string, ok bool, detail string, args ...any) {
	tag := "PASS"
	if !ok {
		tag = "FAIL"
		s.failures++
	}
	fmt.Printf("%s %-26s %s\n", tag, name, fmt.Sprintf(detail, args...))
}

func waitFor(d time.Duration, cond func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return cond()
}

func main0(f func()) { fyne.DoAndWait(f) }

// focus is who has the keyboard: the editor's view, and Fyne's focus.
func (s *selfTest) focus() (view bool, fy fyne.Focusable) {
	main0(func() { fy = s.win.Canvas().Focused() })
	return s.pane.Editor().Focused(), fy
}

func (s *selfTest) views() (vs []synth.View) {
	main0(func() { vs = synth.Views(s.ns) })
	return vs
}

// want is where p's view should be, from Fyne's layout alone.
func (s *selfTest) want(p *fyneembed.Pane) (r [4]float64) {
	main0(func() {
		k := synth.ContentWidth(s.ns) / float64(s.win.Canvas().Size().Width)
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(p)
		sz := p.Size()
		r = [4]float64{float64(pos.X) * k, float64(pos.Y) * k, float64(sz.Width) * k, float64(sz.Height) * k}
	})
	return r
}

func near(v synth.View, r [4]float64) bool {
	return math.Abs(v.X-r[0]) < 1.5 && math.Abs(v.Y-r[1]) < 1.5 && math.Abs(v.W-r[2]) < 1.5 && math.Abs(v.H-r[3]) < 1.5
}

// placed waits until the shown views are exactly at the panes' places.
func (s *selfTest) placed(name string, panes ...*fyneembed.Pane) {
	var vs []synth.View
	ok := waitFor(2*time.Second, func() bool {
		vs = s.views()
		shown := 0
		for _, v := range vs {
			if v.Hidden {
				continue
			}
			shown++
			hit := false
			for _, p := range panes {
				hit = hit || near(v, s.want(p))
			}
			if !hit {
				return false
			}
		}
		return shown == len(panes)
	})
	s.check(name, ok, "views %v, panes at %v", vs, s.want(panes[0]))
}

func (s *selfTest) hidden() bool {
	vs := s.views()
	return len(vs) == 1 && vs[0].Hidden
}

// clickOn clicks the middle of o, then waits until Fyne has delivered the
// click's tap. Fyne holds a click on a DoubleTappable (the terminal) back
// for its double-tap delay before it delivers Tapped (which focuses the
// terminal): a check made sooner sees the state before the click, and the
// held tap lands during whatever comes next (linux review 1, "late tap";
// selftest_tap.go).
func (s *selfTest) clickOn(o fyne.CanvasObject) {
	main0(func() {
		k := synth.ContentWidth(s.ns) / float64(s.win.Canvas().Size().Width)
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(o)
		sz := o.Size()
		synth.Click(s.ns, (float64(pos.X)+float64(sz.Width)/2)*k, (float64(pos.Y)+float64(sz.Height)/2)*k)
	})
	s.tapLanded(o)
}

// run runs the checks and quits. "SELFTEST n failure(s)" is its completion
// line: printed only when the checks return normally, never from a defer, so
// a self-test that panics or crashes mid-way never looks finished to a log
// reader (scripts/check's macos-guest section requires the line).
func (s *selfTest) run() {
	defer s.quit()
	s.checks()
	fmt.Printf("SELFTEST %d failure(s)\n", s.failures)
}

func (s *selfTest) checks() {
	main0(func() {
		s.win.(driver.NativeWindow).RunNative(func(ctx any) {
			switch c := ctx.(type) {
			case driver.MacWindowContext:
				s.ns = c.NSWindow
			case driver.X11WindowContext:
				s.ns = c.WindowHandle
			}
		})
	})
	if runtime.GOOS == "darwin" && synth.ScreenLocked() {
		fmt.Println("NOTE screen locked: the window cannot become key, so the checks of who has the keyboard fail (the view counts as focused only in the key window); synthesized keys still reach its first responder. Run it again unlocked.")
	}
	ok := s.ns != 0 && waitFor(5*time.Second, func() bool { return len(s.views()) == 1 })
	s.check("view attached", ok, "views %d, editor err %v", len(s.views()), s.pane.Editor().Err())
	if !ok {
		return
	}
	if os.Getenv("MINIHARNESS_SELFTEST_ONLY") == "closewoken" {
		s.closeWoken(closeWokenRounds(40)) // selftest_closewoken.go
		return
	}
	if os.Getenv("MINIHARNESS_SELFTEST_ONLY") == "tourback" {
		s.tourBack() // selftest_tourback.go
		return
	}
	isPane := func(f fyne.Focusable) bool { return f == fyne.Focusable(s.pane) }
	isTerm := func(f fyne.Focusable) bool { return f == fyne.Focusable(s.term) }

	// Focus at startup: main focused the pane.
	var view bool
	var fy fyne.Focusable
	ok = waitFor(3*time.Second, func() bool { view, fy = s.focus(); return view && isPane(fy) })
	s.check("startup focus", ok, "view %v fyne %T; %s", view, fy, s.keyInfo())
	s.placed("geometry at start", s.pane)

	// The milestone: open, edit, save, comment, send into the terminal.
	s.milestone()
	main0(func() { s.win.Canvas().Focus(s.pane) })
	waitFor(2*time.Second, func() bool { view, _ = s.focus(); return view })

	// Clicks: the terminal, then the editor.
	s.clickOn(s.term)
	ok = waitFor(2*time.Second, func() bool { view, fy = s.focus(); return !view && isTerm(fy) })
	s.check("click on terminal", ok, "view %v fyne %T", view, fy)
	s.clickOn(s.pane)
	ok = waitFor(2*time.Second, func() bool { view, fy = s.focus(); return view && isPane(fy) })
	s.check("click into editor", ok, "view %v fyne %T", view, fy)
	s.zzLinuxReview1LateTap() // review: zz_linuxreview1_selftest.go

	// ctrl-tab out of the editor to the next Fyne focusable, and back.
	// From Fyne's focus on the pane whatever the click did: from anywhere
	// else "not the pane" holds before the key is even handled.
	main0(func() { s.win.Canvas().Focus(s.pane) })
	waitFor(2*time.Second, func() bool { view, fy = s.focus(); return view && isPane(fy) })
	main0(func() { synth.Key(s.ns, "\t", 48, synth.Control) })
	ok = waitFor(2*time.Second, func() bool { view, fy = s.focus(); return !view && fy != nil && !isPane(fy) })
	s.check("ctrl-tab out", ok, "view %v fyne %T", view, fy)
	main0(func() { s.win.Canvas().Focus(s.pane) })
	ok = waitFor(2*time.Second, func() bool { view, fy = s.focus(); return view && isPane(fy) })
	s.check("focus back in", ok, "view %v fyne %T", view, fy)

	// A host shortcut typed in the editor goes to the host (Cmd-1; Ctrl-1
	// on Linux, where synth presses Command as Ctrl).
	main0(func() { synth.Key(s.ns, "1", 18, synth.Command) })
	ok = waitFor(2*time.Second, func() bool { view, fy = s.focus(); return !view && isTerm(fy) })
	s.check("host shortcut Cmd-1", ok, "view %v fyne %T", view, fy)

	// A key typed now, the terminal having the keyboard and the pointer
	// still over the editor's view (the click above put it there on X11):
	// the terminal gets it, the editor does not. X sends a key to the
	// window under the pointer when it lies inside the focus window, unless
	// the view has stopped listening for keys (note 11, "Linux embedding").
	s.cleanEditor()
	typed0, _, _ := s.rec.seen()
	main0(func() { synth.Key(s.ns, "x", keyCodes['x'], 0) })
	ok = waitFor(2*time.Second, func() bool { t, _, _ := s.rec.seen(); return strings.Contains(t[len(typed0):], "x") })
	dirty := s.pane.Editor().State().Dirty
	s.check("keys to the terminal", ok && !dirty, "terminal got the key %v, editor dirty %v", ok, dirty)
	main0(func() { s.win.Canvas().Focus(s.pane) })
	waitFor(2*time.Second, func() bool { view, _ = s.focus(); return view })

	// Every host shortcut from every pane, each checked with a key.
	s.hostShortcuts()
	s.reservedKeys()
	s.captureByCheck()
	s.zzLinuxReview2QuickClick()                 // review: zz_linuxreview2_selftest.go
	s.zzLinuxReview3BackByTerminal()             // review: zz_linuxreview3_selftest.go
	s.zzLinuxReview4OpenAfterSelection()         // review: zz_linuxreview4_selftest.go
	s.zzLinuxReview5OpenAroundWindowReturn()     // review: zz_linuxreview5_selftest.go
	s.zzLinuxReview6OpenAwayBackByTerminal()     // review: zz_linuxreview6_selftest.go
	s.zzFableOpenAwayOnAnotherWorkspace()        // review: zz_fable_selftest.go
	s.zzFableDialogGoneWhileAwayBackByTerminal() // review: zz_fable_selftest.go

	// Resize and split moves.
	main0(func() { s.win.Resize(fyne.NewSize(1000, 620)) })
	s.placed("geometry after resize", s.pane)
	main0(func() { s.split.SetOffset(0.3) })
	s.placed("geometry after split", s.pane)

	// Two editor views.
	second, err := fyneembed.New(s.win, embed.Options{Root: s.root}, fyneembed.Options{})
	s.check("second editor made", err == nil, "%v", err)
	if err == nil {
		main0(func() {
			s.split.Trailing = container.NewVSplit(s.pane, second)
			s.split.Refresh()
		})
		ok = waitFor(5*time.Second, func() bool { return len(s.views()) == 2 })
		s.check("second view attached", ok, "views %d", len(s.views()))
		s.placed("two views placed", s.pane, second)
		main0(func() {
			s.split.Trailing = s.pane
			s.split.Refresh()
		})
		cerr := second.Close() // no file open: clean, so it closes (R95: else it refuses)
		ok = cerr == nil && waitFor(3*time.Second, func() bool {
			select {
			case <-second.Editor().Done():
				return len(s.views()) == 1
			default:
				return false
			}
		})
		s.check("second view closed", ok, "close %v, views %d", cerr, len(s.views()))
		s.placed("first view placed again", s.pane)
	}
	s.closeWoken(closeWokenRounds(8)) // editors let go of while redrawn: selftest_closewoken.go
	s.placed("first view placed after close woken", s.pane)

	// Hide and show the widget.
	main0(func() { s.pane.Hide() })
	ok = waitFor(time.Second, s.hidden)
	s.check("pane hidden", ok, "views %v", s.views())
	main0(func() { s.pane.Show() })
	s.placed("pane shown", s.pane)

	// A Fyne dialog over the editor: the view gets out of its way.
	main0(func() { s.win.Canvas().Focus(s.pane) })
	waitFor(2*time.Second, func() bool { view, _ = s.focus(); return view })
	held, _ := s.tapHeld() // a tap landing under the dialog would decide where focus comes back
	var d dialog.Dialog
	main0(func() {
		d = dialog.NewInformation("self-test", "a dialog over the editor", s.win)
		d.Show()
	})
	// The view hides at once; its loss of the keyboard is told through the
	// main loop (a settle after Gio's resign), which is behind while the
	// dialog draws (in the macOS guest, with software GL, ~1 s at times):
	// the same 3 s as the other reports here, and how long it took.
	t0 := time.Now()
	ok = waitFor(3*time.Second, func() bool { view, _ = s.focus(); return s.hidden() && !view })
	s.check("dialog: view hidden", ok, "views %v view focus %v after %v", s.views(), view, time.Since(t0).Round(time.Millisecond))
	main0(func() { d.Hide() })
	ok = waitFor(2*time.Second, func() bool { view, fy = s.focus(); return !s.hidden() && view && isPane(fy) })
	s.check("dialog gone: back, focused", ok && !held, "views %v view %v fyne %T; a click's tap still held when the dialog came %v", s.views(), view, fy, held)

	// Teardown.
	cerr := s.pane.Close() // the checks leave it clean (cleanEditor); R95: else it refuses
	ok = cerr == nil && waitFor(3*time.Second, func() bool {
		select {
		case <-s.pane.Editor().Done():
			return len(s.views()) == 0
		default:
			return false
		}
	})
	s.check("teardown", ok, "close %v, views %d", cerr, len(s.views()))
}

// watchdog ends the process with a failure if the self-test or the quit
// after it hangs: the run must exit non-zero, not wait forever.
func (s *selfTest) watchdog(d time.Duration) {
	time.Sleep(d)
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	fmt.Printf("FAIL %-26s the self-test did not finish in %v; goroutines:\n%s\nSELFTEST hung\n", "watchdog", d, buf)
	if s.tmp != "" {
		os.RemoveAll(s.tmp)
	}
	os.Exit(1)
}
