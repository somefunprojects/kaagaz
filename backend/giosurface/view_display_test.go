//go:build darwin && !ios && giosurface_display

package giosurface

// The display self-test of embedded views: a bare AppKit window as host,
// editor views inside it, driven in-process with synthesized events and the
// calls an input method makes. It needs an unlocked, awake display, and
// puts ONE window on it for a few seconds.
//
//	go test -tags giosurface_display -run TestViewDisplay -v ./backend/giosurface
//
// It prints PASS or FAIL per check. What it cannot show (a real keyboard,
// a real input method, a pointer, a second display) is listed in README.md.

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestMain gives the main thread to AppKit, as a host application does,
// and runs the tests beside it.
func TestMain(m *testing.M) {
	testgit.ClearInherited()
	go func() {
		code := m.Run()
		os.Exit(code)
	}()
	dthAppRun()
	select {}
}

// dprobe wraps the real editor and records, at the end of each frame, what
// the test reads. The editor is touched on its own goroutine only.
type dprobe struct {
	*view.Editor
	mu sync.Mutex
	st dsnap
}

type dsnap struct {
	frames       int
	text         string
	selA, selB   int
	marked       bool
	scrollY      float64
	focused      bool
	size         port.Point
	scale        float32
	pointers     int
	focusIn, out int
}

func (p *dprobe) Event(h port.Host, e port.Event) {
	p.Editor.Event(h, e)
	p.mu.Lock()
	switch e := e.(type) {
	case port.FocusEvent:
		p.st.focused = e.Focused
		if e.Focused {
			p.st.focusIn++
		} else {
			p.st.out++
		}
	case port.PointerEvent:
		p.st.pointers++
	}
	p.mu.Unlock()
}

func (p *dprobe) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	p.Editor.Frame(h, f, c, s)
	a, b := p.Editor.Selection()
	_, _, mok := p.Editor.MarkedRange()
	p.mu.Lock()
	p.st.frames++
	p.st.text = p.Editor.Text()
	p.st.selA, p.st.selB = a, b
	p.st.marked = mok
	p.st.scrollY = p.Editor.ScrollY()
	p.st.focused = p.Editor.Focused()
	p.st.size, p.st.scale = f.Size, f.Scale
	p.mu.Unlock()
}

func (p *dprobe) snap() dsnap {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.st
}

func newProbe(name string) *dprobe {
	var sb strings.Builder
	for i := range 400 {
		fmt.Fprintf(&sb, "%s line %d: the quick brown fox\n", name, i)
	}
	ed := view.NewEditor(view.NewDocument(sb.String(), buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	return &dprobe{Editor: ed}
}

// onMainWait runs f on the main thread and waits. Not for the main thread.
func onMainWait(f func()) {
	done := make(chan struct{})
	postMain(func() { f(); close(done) })
	<-done
}

// dthControl shows a control window for about as long as a test window is
// usually on screen, then closes (drop: orders out) and drops it. Its
// address. Not on the main thread: it waits for the main loop.
func dthControl(drop bool) uintptr {
	var w uintptr
	onMainWait(func() { w = dthControlShow() })
	for range 20 {
		time.Sleep(20 * time.Millisecond)
		onMainWait(func() {})
	}
	onMainWait(func() { dthControlEnd(w, drop) })
	return w
}

func waitFor(d time.Duration, cond func() bool) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

func near4(a, b [4]float64, tol float64) bool {
	for i := range a {
		if d := a[i] - b[i]; d > tol || d < -tol {
			return false
		}
	}
	return true
}

// hostSide is what the host's callbacks recorded. They must all run on the
// main thread.
type hostSide struct {
	mu      sync.Mutex
	focus   map[string][]bool
	out     []bool
	keys    []KeyPress
	take    func(KeyPress) bool
	offMain int
}

func (h *hostSide) note() {
	if !dthIsMain() {
		h.offMain++
	}
}

func (h *hostSide) options(name string, win uintptr) ViewOptions {
	return ViewOptions{
		Parent: win,
		OnFocus: func(has bool, _ FocusCause) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.note()
			h.focus[name] = append(h.focus[name], has)
		},
		OnFocusOut: func(backward bool) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.note()
			h.out = append(h.out, backward)
		},
		HostKey: func(k KeyPress) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.note()
			h.keys = append(h.keys, k)
			return h.take != nil && h.take(k)
		},
	}
}

func (h *hostSide) setTake(f func(KeyPress) bool) { h.mu.Lock(); h.take = f; h.mu.Unlock() }
func (h *hostSide) nKeys() int                    { h.mu.Lock(); defer h.mu.Unlock(); return len(h.keys) }
func (h *hostSide) lastFocus(name string) (bool, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.focus[name]
	if len(f) == 0 {
		return false, 0
	}
	return f[len(f)-1], len(f)
}
func (h *hostSide) outs() []bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]bool(nil), h.out...)
}

func TestViewDisplay(t *testing.T) {
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): the display self-test was NOT run")
	}
	check := func(name string, ok bool, detail string, args ...any) {
		t.Helper()
		tag := "PASS"
		if !ok {
			tag = "FAIL"
			t.Errorf("%s: %s", name, fmt.Sprintf(detail, args...))
		}
		fmt.Printf("%s %-34s %s\n", tag, name, fmt.Sprintf(detail, args...))
	}
	const sec = time.Second

	var win, content uintptr
	var windows0, ours0, live0 int
	onMainWait(func() {
		windows0, ours0 = dthWindowCount(), dthWindowCountOurs()
		live0 = liveNativeViews()
		win = dthWindowNew(900, 600)
		content = dthContentView(win)
	})
	closed := false
	defer func() {
		if !closed {
			onMainWait(func() { dthWindowClose(win) })
		}
	}()

	host := &hostSide{focus: map[string][]bool{}}
	pa, pb := newProbe("A"), newProbe("B")
	// A is made off the main thread, B on it: NewView must return at once
	// on the main thread too (Gio makes the window there, later).
	a := NewView(pa, host.options("A", win))
	var b *View
	t0 := time.Now()
	var onMainTook time.Duration
	onMainWait(func() {
		b = NewView(pb, host.options("B", win))
		b.SetFrame(500, 0, 400, 600)
		onMainTook = time.Since(t0)
	})
	a.SetFrame(100, 0, 400, 600)
	ok := waitFor(5*sec, func() bool { return pa.snap().frames > 0 && pb.snap().frames > 0 })
	check("two views draw", ok, "frames A=%d B=%d; NewView+SetFrame on the main thread returned in %v", pa.snap().frames, pb.snap().frames, onMainTook.Round(time.Millisecond))
	if !ok {
		a.Close()
		b.Close()
		t.Fatalf("no frames: A err %v, B err %v", a.Err(), b.Err())
	}
	na, nb := nativePtr(a), nativePtr(b)
	time.Sleep(300 * time.Millisecond)

	var vis, wins int
	onMainWait(func() { vis, wins = dthVisibleWindows(), dthWindowCount() })
	check("no extra window", vis == 1 && wins == windows0+1, "visible windows %d (want 1), windows %d (want %d): Gio's own windows never showed and are closed", vis, wins, windows0+1)

	// Focus at startup (the spike's FAIL): nothing was clicked, the host
	// has the keyboard, so neither editor may believe it has.
	var fr uintptr
	onMainWait(func() { fr = dthFirstResponder(win) })
	_, na1 := host.lastFocus("A")
	_, nb1 := host.lastFocus("B")
	check("focus at startup", fr == content && !a.Focused() && !b.Focused() && !pa.snap().focused && !pb.snap().focused && na1 == 0 && nb1 == 0,
		"first responder is the host=%v A.Focused=%v B.Focused=%v editors %v %v OnFocus calls %d %d", fr == content, a.Focused(), b.Focused(), pa.snap().focused, pb.snap().focused, na1, nb1)

	var isKey bool
	onMainWait(func() { isKey = dthIsKey(win) })
	if !isKey {
		fmt.Println("INFO the host window is not key (the app could not be made active): its becoming key is simulated with the notification AppKit posts")
		onMainWait(func() { dthFakeKey(win, true) })
	}

	geometry := func(label string, v *View, p *dprobe, nv uintptr, want [4]float64) {
		t.Helper()
		var got [4]float64
		ok := waitFor(2*sec, func() bool {
			onMainWait(func() { got = dthViewFrame(win, nv) })
			s := p.snap()
			return near4(want, got, 0.5) && near4([4]float64{float64(s.size.X), float64(s.size.Y)}, [4]float64{want[2], want[3]}, 1)
		})
		s := p.snap()
		check("geometry "+label, ok, "want %v, view %v, Gio size %.0fx%.0f", want, got, s.size.X, s.size.Y)
	}
	geometry("A start", a, pa, na, [4]float64{100, 0, 400, 600})
	geometry("B start", b, pb, nb, [4]float64{500, 0, 400, 600})

	// Focus() from a goroutine.
	a.Focus()
	ok = waitFor(2*sec, func() bool { return a.Focused() && pa.snap().focused })
	onMainWait(func() { fr = dthFirstResponder(win) })
	fa, _ := host.lastFocus("A")
	waitFor(sec, func() bool { f, _ := host.lastFocus("A"); return f })
	fa, _ = host.lastFocus("A")
	check("Focus() A", ok && fr == na && !b.Focused() && !pb.snap().focused && fa, "first responder is A=%v A.Focused=%v editor A=%v B=%v OnFocus(A)=%v", fr == na, a.Focused(), pa.snap().focused, pb.snap().focused, fa)

	key := func(chars string, code uint16, mods uint64) {
		onMainWait(func() { dthKey(win, chars, code, mods) })
	}
	key("", 124, 0) // right arrow: a plain caret
	time.Sleep(100 * time.Millisecond)
	before := pa.snap().text
	textB := pb.snap().text
	key("x", 7, 0)
	ok = waitFor(2*sec, func() bool { return pa.snap().text != before })
	check("key into A", ok && len(pa.snap().text) == len(before)+1 && pb.snap().text == textB, "len %d -> %d, B untouched=%v", len(before), len(pa.snap().text), pb.snap().text == textB)
	key("z", 6, dthCmd)
	ok = waitFor(2*sec, func() bool { return pa.snap().text == before })
	check("cmd-Z in A", ok, "text restored=%v", ok)

	// Plain Tab stays with the editor.
	outs0 := len(host.outs())
	key("\t", 48, 0)
	ok = waitFor(2*sec, func() bool { return pa.snap().text != before })
	onMainWait(func() { fr = dthFirstResponder(win) })
	check("Tab stays in the editor", ok && fr == na && len(host.outs()) == outs0, "text changed=%v, A still first responder=%v, OnFocusOut calls %d", ok, fr == na, len(host.outs())-outs0)
	key("z", 6, dthCmd)
	waitFor(2*sec, func() bool { return pa.snap().text == before })

	// Click moves the keyboard: into B, onto the host, back into A.
	selB, ptrB := pb.snap().selA, pb.snap().pointers
	onMainWait(func() { dthClick(win, nb, 80, 30) })
	ok = waitFor(2*sec, func() bool { return b.Focused() && !a.Focused() && pb.snap().pointers > ptrB })
	onMainWait(func() { fr = dthFirstResponder(win) })
	waitFor(sec, func() bool { f, _ := host.lastFocus("A"); return !f })
	fa, _ = host.lastFocus("A")
	fb, _ := host.lastFocus("B")
	check("click into B", ok && fr == nb && pb.snap().focused && !pa.snap().focused && !fa && fb,
		"first responder is B=%v B.Focused=%v A.Focused=%v caret %d -> %d OnFocus A=%v B=%v", fr == nb, b.Focused(), a.Focused(), selB, pb.snap().selA, fa, fb)
	onMainWait(func() { dthClick(win, 0, 40, 60) })
	ok = waitFor(2*sec, func() bool { return !b.Focused() && !pb.snap().focused })
	onMainWait(func() { fr = dthFirstResponder(win) })
	check("click on the host", ok && fr == content && !a.Focused(), "first responder is the host=%v B.Focused=%v", fr == content, b.Focused())
	onMainWait(func() { dthClick(win, na, 120, 50) })
	ok = waitFor(2*sec, func() bool { return a.Focused() && pa.snap().focused })
	onMainWait(func() { fr = dthFirstResponder(win) })
	check("click into A", ok && fr == na && !b.Focused(), "first responder is A=%v", fr == na)

	// HostKey: the host takes cmd-S and a plain J; the editor sees neither,
	// the host's content view gets them (key-down and key-up).
	before = pa.snap().text
	var hk0 hostKeys
	onMainWait(func() { hk0 = dthHostKeys(win) })
	n0 := host.nKeys()
	host.setTake(func(k KeyPress) bool { return k.Code == 1 || k.Code == 38 })
	key("s", 1, dthCmd)
	var hk hostKeys
	ok = waitFor(2*sec, func() bool {
		onMainWait(func() { hk = dthHostKeys(win) })
		return hk.downs == hk0.downs+1 && hk.ups == hk0.ups+1
	})
	check("HostKey takes cmd-S", ok && hk.lastDown == 1 && hk.lastUp == 1 && host.nKeys() > n0, "host content view: key-downs +%d (code %d), key-ups +%d; HostKey calls +%d", hk.downs-hk0.downs, hk.lastDown, hk.ups-hk0.ups, host.nKeys()-n0)
	key("j", 38, 0)
	ok = waitFor(2*sec, func() bool {
		onMainWait(func() { hk = dthHostKeys(win) })
		return hk.downs == hk0.downs+2 && hk.ups == hk0.ups+2
	})
	time.Sleep(150 * time.Millisecond)
	onMainWait(func() { fr = dthFirstResponder(win) })
	check("HostKey takes plain J", ok && hk.lastDown == 38 && hk.lastUp == 38 && pa.snap().text == before && fr == na,
		"host got down+up of code 38=%v, editor text unchanged=%v, A keeps the keyboard=%v", ok, pa.snap().text == before, fr == na)
	key("k", 40, 0) // not taken
	ok = waitFor(2*sec, func() bool { return len(pa.snap().text) == len(before)+1 })
	onMainWait(func() { hk = dthHostKeys(win) })
	check("HostKey passes K", ok && hk.downs == hk0.downs+2, "editor got it=%v, host key-downs still +%d", ok, hk.downs-hk0.downs)
	key("z", 6, dthCmd)
	waitFor(2*sec, func() bool { return pa.snap().text == before })
	host.setTake(nil)

	// ctrl-tab and ctrl-shift-tab leave the view.
	outs0 = len(host.outs())
	key("\t", 48, dthCtrl)
	ok = waitFor(2*sec, func() bool { return len(host.outs()) == outs0+1 && !a.Focused() })
	onMainWait(func() { fr = dthFirstResponder(win) })
	o := host.outs()
	check("ctrl-tab out of A", ok && !o[len(o)-1] && fr == content && pa.snap().text == before, "OnFocusOut(backward=%v) calls +%d, first responder is the host=%v, text unchanged=%v", o[len(o)-1], len(o)-outs0, fr == content, pa.snap().text == before)
	onMainWait(func() { a.Focus() }) // Focus() on the main thread
	waitFor(2*sec, func() bool { return a.Focused() })
	key("\x19", 48, dthCtrl|dthShift)
	ok = waitFor(2*sec, func() bool { return len(host.outs()) == outs0+2 && !a.Focused() })
	o = host.outs()
	check("ctrl-shift-tab out of A", ok && o[len(o)-1], "OnFocusOut calls %v", o[outs0:])

	// Scroll.
	y0 := pa.snap().scrollY
	onMainWait(func() { dthScroll(win, na, 100, 100, -240) })
	ok = waitFor(2*sec, func() bool { return pa.snap().scrollY != y0 })
	check("scroll A", ok, "scrollY %.0f -> %.0f", y0, pa.snap().scrollY)

	// Clipboard: copy all of A, paste into B. The user's clipboard text is
	// put back; a clipboard holding something that is not text is left alone.
	var only bool
	onMainWait(func() { only = dthPasteboardOnlyOther() })
	if only {
		fmt.Println("SKIP clipboard: the clipboard holds something that is not text; not overwriting it")
	} else {
		var saved string
		var had bool
		onMainWait(func() { saved, had = dthPasteboardGet() })
		a.Focus()
		waitFor(2*sec, func() bool { return a.Focused() })
		key("a", 0, dthCmd)
		key("c", 8, dthCmd)
		var got string
		ok = waitFor(2*sec, func() bool { onMainWait(func() { got, _ = dthPasteboardGet() }); return got == pa.snap().text })
		check("copy from A", ok, "clipboard holds A's text=%v (%d bytes)", ok, len(got))
		b.Focus()
		waitFor(2*sec, func() bool { return b.Focused() })
		lb := len(pb.snap().text)
		key("v", 9, dthCmd)
		ok = waitFor(2*sec, func() bool { return len(pb.snap().text) > lb })
		check("paste into B", ok && strings.Contains(pb.snap().text, "A line 7:"), "B grew by %d bytes", len(pb.snap().text)-lb)
		key("z", 6, dthCmd)
		waitFor(2*sec, func() bool { return len(pb.snap().text) == lb })
		onMainWait(func() { dthPasteboardSet(saved, had) })
	}

	// Host resize: the host lays out again, on the main thread.
	onMainWait(func() {
		dthWindowResize(win, 1000, 500)
		a.SetFrame(100, 0, 300, 500)
		b.SetFrame(400, 0, 600, 500)
	})
	geometry("A resized", a, pa, na, [4]float64{100, 0, 300, 500})
	geometry("B resized", b, pb, nb, [4]float64{400, 0, 600, 500})

	// Scale: Gio draws at the window's backing scale; a change of backing
	// (another display) makes it draw again. Only the wiring: this machine
	// has one scale.
	var sc [4]float64
	var fr4 [4]float64
	onMainWait(func() { sc, fr4 = dthScales(win, na), dthViewFrame(win, na) })
	s := pa.snap()
	check("backing scale", sc[0] == sc[1] && float64(s.scale) == sc[0] && (sc[2] == 0 || (sc[2]-fr4[2]*sc[0] < 2 && fr4[2]*sc[0]-sc[2] < 2)),
		"window %.1f layer %.1f Gio %.1f drawable %.0fx%.0f for %.0fx%.0f pt", sc[0], sc[1], s.scale, sc[2], sc[3], fr4[2], fr4[3])
	// The notification makes Gio draw (it reads the scale at every draw).
	// With the scale unchanged nothing asks the client for a new paint: the
	// frame replays the last one (R47.7, gio.go paint), so the count is of
	// Gio's frames, not the client's. Counted once Gio is quiet.
	quiet := func() uint64 {
		n := gioFrames.Load()
		for end := time.Now().Add(2 * sec); time.Now().Before(end); {
			time.Sleep(150 * time.Millisecond)
			m := gioFrames.Load()
			if m == n {
				break
			}
			n = m
		}
		return n
	}
	f0 := quiet()
	onMainWait(func() { dthFakeBackingChange(win) })
	ok = waitFor(2*sec, func() bool { return gioFrames.Load() > f0 })
	check("backing change redraws", ok, "Gio frames %d -> %d after the notification", f0, gioFrames.Load())

	// The window stops being key: the editor loses the keyboard without
	// losing first responder, and gets it back. A real change of key window
	// (another window of the application becomes key): the view reads who
	// has the keyboard from AppKit (dtv_owns), so a notification alone,
	// with the window still key, changes nothing.
	a.Focus()
	waitFor(2*sec, func() bool { return a.Focused() })
	var other uintptr // the window that took key, closed again (no leaks)
	if isKey {
		onMainWait(func() { other = dthStealKey() })
		var stolen bool
		ok = waitFor(2*sec, func() bool {
			onMainWait(func() { stolen = !dthIsKey(win) })
			return stolen && !a.Focused() && !pa.snap().focused
		})
		onMainWait(func() { fr = dthFirstResponder(win) })
		ok2 := ok && fr == na
		onMainWait(func() { dthGiveKeyBack(win, other) })
		ok = waitFor(2*sec, func() bool { return a.Focused() && pa.snap().focused })
		check("window resigns and becomes key", ok && ok2, "another window key=%v; lost while not key=%v (still first responder), back=%v", stolen, ok2, ok)
	} else {
		check("window resigns and becomes key", false, "not shown: the app is not active, so no window of it can become key (run it on an unlocked display)")
	}

	// Hide: a hidden view holds no keyboard and gets no keys.
	before = pa.snap().text
	onMainWait(func() { hk0 = dthHostKeys(win) })
	a.SetHidden(true)
	var hidden bool
	ok = waitFor(2*sec, func() bool {
		onMainWait(func() { hidden, fr = dthViewHidden(na), dthFirstResponder(win) })
		return hidden && fr == content && !a.Focused() && !pa.snap().focused
	})
	key("x", 7, 0)
	okKey := waitFor(2*sec, func() bool { onMainWait(func() { hk = dthHostKeys(win) }); return hk.downs == hk0.downs+1 })
	a.Focus() // must wait for the view to show
	time.Sleep(150 * time.Millisecond)
	onMainWait(func() { fr = dthFirstResponder(win) })
	check("hide A", ok && okKey && pa.snap().text == before && fr == content,
		"hidden=%v keyboard back at the host=%v A.Focused=%v; a key went to the host=%v, not the editor=%v; Focus() while hidden waits=%v", hidden, fr == content, a.Focused(), okKey, pa.snap().text == before, fr == content)
	fs0 := pa.snap().frames
	a.SetHidden(false)
	ok = waitFor(2*sec, func() bool {
		onMainWait(func() { hidden, fr = dthViewHidden(na), dthFirstResponder(win) })
		return !hidden && pa.snap().frames > fs0 && fr == na && a.Focused()
	})
	check("show A", ok, "hidden=%v frames %d -> %d, the waiting Focus() applied=%v", hidden, fs0, pa.snap().frames, fr == na)

	// Input method: the calls an IME makes, into B.
	b.Focus()
	waitFor(2*sec, func() bool { return b.Focused() })
	tb := pb.snap().text
	var has bool
	onMainWait(func() { has = dthSetMarked(nb, "にほん", 3) })
	ok = waitFor(2*sec, func() bool { return pb.snap().marked })
	check("IME marked text in B", has && ok, "hasMarkedText=%v editor marked=%v", has, pb.snap().marked)
	var caret, vr [4]float64
	onMainWait(func() { caret, vr = dthCaretRect(nb) })
	inside := caret[0] >= vr[0] && caret[0] <= vr[0]+vr[2] && caret[1] >= vr[1] && caret[1] <= vr[1]+vr[3]
	check("IME candidate rect in B", inside && caret[3] > 0, "caret %.0f inside view %.0f (screen points)", caret, vr)
	// While marked text is open the host is not asked and ctrl-tab does not
	// leave: the input method keeps every key.
	n0, outs0 = host.nKeys(), len(host.outs())
	host.setTake(func(KeyPress) bool { return true })
	onMainWait(func() { hk0 = dthHostKeys(win) })
	key("\t", 48, dthCtrl)
	time.Sleep(300 * time.Millisecond)
	onMainWait(func() { hk, fr = dthHostKeys(win), dthFirstResponder(win) })
	host.setTake(nil)
	check("keys stay with the IME", host.nKeys() == n0 && len(host.outs()) == outs0 && hk.downs == hk0.downs && fr == nb,
		"HostKey calls +%d, OnFocusOut +%d, host key-downs +%d, B keeps the keyboard=%v", host.nKeys()-n0, len(host.outs())-outs0, hk.downs-hk0.downs, fr == nb)
	onMainWait(func() { dthSetMarked(nb, "にほん", 3); has = dthInsert(nb, "日本") })
	ok = waitFor(2*sec, func() bool { s := pb.snap(); return !s.marked && strings.Contains(s.text, "日本") })
	check("IME commit in B", ok && !has, "text grew by %d bytes", len(pb.snap().text)-len(tb))

	// Close one view (on the main thread, while it has the keyboard); the
	// other stays.
	a.Focus()
	waitFor(2*sec, func() bool { return a.Focused() })
	t1 := time.Now()
	onMainWait(func() { a.Close(); a.Close() })
	var doneA bool
	select {
	case <-a.Done():
		doneA = true
	case <-time.After(3 * sec):
	}
	took := time.Since(t1)
	var live int
	ok = waitFor(2*sec, func() bool {
		onMainWait(func() { live, fr = liveNativeViews(), dthFirstResponder(win) })
		f, _ := host.lastFocus("A")
		return live == live0+1 && fr == content && !f
	})
	fa, _ = host.lastFocus("A")
	check("close A", doneA && ok && a.Err() == nil && !a.Focused(), "Done after %v, Err=%v, live Gio views %d (want %d), keyboard back at the host=%v, OnFocus(A)=%v", took.Round(time.Millisecond), a.Err(), live, live0+1, fr == content, fa)
	b.Focus()
	waitFor(2*sec, func() bool { return b.Focused() })
	lb := len(pb.snap().text)
	key("x", 7, 0)
	ok = waitFor(2*sec, func() bool { return len(pb.snap().text) == lb+1 })
	check("B lives on", ok, "a key reached B after A closed=%v", ok)

	// A view made after another closed; closed again. And one closed
	// before it ever appeared.
	pc := newProbe("C")
	c := NewView(pc, host.options("C", win))
	c.SetFrame(100, 0, 300, 500)
	ok = waitFor(5*sec, func() bool { return pc.snap().frames > 0 })
	c.Close()
	var doneC, doneD bool
	select {
	case <-c.Done():
		doneC = true
	case <-time.After(3 * sec):
	}
	pd := newProbe("D")
	d := NewView(pd, host.options("D", win))
	d.Close()
	select {
	case <-d.Done():
		doneD = true
	case <-time.After(5 * sec):
	}
	check("open and close C; close D at once", ok && doneC && doneD && c.Err() == nil && d.Err() == nil && pd.snap().frames == 0,
		"C drew=%v Done=%v Err=%v; D Done=%v Err=%v frames=%d", ok, doneC, c.Err(), doneD, d.Err(), pd.snap().frames)

	// The parent window closes while B is still open.
	closed = true
	onMainWait(func() { dthWindowClose(win) })
	var doneB bool
	select {
	case <-b.Done():
		doneB = true
	case <-time.After(3 * sec):
	}
	check("parent closes first", doneB && errors.Is(b.Err(), ErrParentClosed), "B Done=%v Err=%v", doneB, b.Err())

	// Nothing left behind: no Gio view, no view record, no window of ours
	// but the closed ones AppKit itself keeps. A window shown and then
	// closed can stay among the application's windows for a while (the
	// macOS 26 guest keeps every one, a plain AppKit window with no view of
	// ours included, for 10 s and more): a control window shown and closed
	// here is the yardstick, and a closed window of this test held more
	// (a higher retain count) is held by us. The system's own windows
	// (TextInputUI's TUINSWindow) are not counted.
	var ctl uintptr
	ctl = dthControl(false)
	var recs, ours, rcCtl int
	var held []string
	ok = waitFor(3*sec, func() bool {
		held = held[:0]
		onMainWait(func() {
			live, ours, rcCtl = liveNativeViews(), dthWindowCountOurs(), dthWindowRC(ctl)
			kept := 0
			for _, w := range []struct {
				name string
				p    uintptr
			}{{"host", win}, {"control", ctl}, {"other", other}} {
				rc := -1
				if w.p != 0 {
					rc = dthWindowRC(w.p)
				}
				if rc < 0 {
					continue
				}
				kept++
				if w.name != "control" && (rcCtl < 0 || rc > rcCtl) {
					held = append(held, fmt.Sprintf("%s rc %d (control %d)", w.name, rc, rcCtl))
				}
			}
			ours -= kept
		})
		recs = liveViewRecords()
		return live == live0 && ours == ours0 && recs == 0 && len(held) == 0
	})
	var winList string
	onMainWait(func() { winList = zz2Windows() })
	check("no leaks", ok, "live Gio views %d (want %d), windows of ours not closed %d (want %d), view records %d (want 0), closed windows held beyond AppKit's own %v; windows: %s",
		live, live0, ours, ours0, recs, held, winList)
	host.mu.Lock()
	off := host.offMain
	host.mu.Unlock()
	check("callbacks on the main thread", off == 0, "%d callbacks ran elsewhere", off)
	if !isKey {
		fmt.Println("INFO not shown by this run: the real key-window transitions (the app was not active)")
	}
}
