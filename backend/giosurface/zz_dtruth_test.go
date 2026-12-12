package giosurface

import (
	"math/rand"
	"testing"
)

// platNative is a platform the test drives on its own: AppKit's key window
// and first responder (X11 alike: the window active, the X focus on the
// view). Its answer to "does the view have the keyboard" is key && first,
// whatever the view asked or Gio said. Its focus, blur and hide are what
// darwinView's do to AppKit, with the notes darwinView makes (a cause only
// when the keyboard moves now); press, hostPress, setKey and steal are what
// the person, the host's toolkit and the window server do, each with the
// trigger the platform half sends (focusMoved). want is the cause of the act
// that last made the view own the keyboard: the oracle for a gain told.
type platNative struct {
	v      *View
	key    bool // the parent is the key (active) window
	first  bool // the view is its first responder (X: has the focus there)
	shown  bool
	refuse bool // the window will not hand the keyboard over
	want   FocusCause
	// amb: a steal the platform told nobody of (no note cleared) came after
	// the last read: the cause of the next gain is not checked.
	amb, lastAmb bool
}

func (p *platNative) owning() bool { return p.key && p.first }

// gained records the act's cause if it made the view own the keyboard.
func (p *platNative) gained(was bool, c FocusCause) {
	if !was && p.owning() {
		p.want = c
	}
}

func (p *platNative) setFrame(viewRect) {}
func (p *platNative) setHidden(h bool) {
	p.shown = !h
	if h {
		p.v.clearCause()
		p.first = false
	}
}
func (p *platNative) focus(restore bool) {
	if p.refuse || !p.shown {
		p.v.focusRefused()
		return
	}
	c := FocusHost
	if restore {
		c = FocusReactivate
	}
	was := p.owning()
	if p.key && !p.first {
		p.v.noteCause(c)
	}
	p.first = true
	p.gained(was, c)
}
func (p *platNative) blur() {
	p.v.clearCause()
	p.first = false
}
func (p *platNative) detach() { p.first = false }
func (p *platNative) owns() bool {
	p.lastAmb, p.amb = p.amb, false
	return p.owning()
}

// The person presses in the view: it activates the window and becomes
// first responder (noted first, as dtvPressed does, unless it owns already).
func (p *platNative) press() {
	if !p.shown {
		return
	}
	was := p.owning()
	if !was {
		p.v.noteCause(FocusPress)
	}
	p.key, p.first = true, true
	p.gained(was, FocusPress)
	p.v.focusMoved()
}

// The person presses a host widget: the window is active, the widget takes
// the keyboard (hostPressedID).
func (p *platNative) hostPress() {
	p.v.hostPressed()
	p.v.clearCause()
	p.key, p.first = true, false
	p.v.focusMoved()
}

// The window becomes key or resigns (keyChanged), by alt-tab, another
// application, the window manager.
func (p *platNative) setKey(k bool) {
	was := p.owning()
	p.key = k
	if !k {
		p.v.clearCause()
	}
	p.gained(was, FocusReactivate)
	p.v.focusMoved()
}

// The host's toolkit moves its first responder by itself (no press told,
// no note cleared); Gio hears its view resign (the trigger).
func (p *platNative) steal() {
	if p.first {
		p.amb = true
	}
	p.first = false
	p.v.focusMoved()
}

func drain(m *fakeMain) {
	for i := 0; i < 50 && m.turn() > 0; i++ {
	}
}

func truthView(t *testing.T, onMain bool, check func(has bool, c FocusCause)) (*View, *platNative, *fakeMain) {
	v, _, m := testView(ViewOptions{OnFocus: check}, onMain)
	p := &platNative{v: v}
	v.native = p
	v.captured()
	v.SetFrame(0, 0, 10, 10)
	drain(m)
	return v, p, m
}

// Random host calls, platform acts (presses, host presses, the window
// becoming key or not, silent steals, refusals) and partial main-thread
// turns. The host is told states (never the same twice), each one the
// platform holds as it is told; a gain says the cause of the act that made
// the view own the keyboard; once the queue is drained the host was last
// told what the platform holds. The model is the platform, not the view.
func TestDTruthToldIsPlatform(t *testing.T) {
	r := rand.New(rand.NewSource(14))
	for i := range 5000 {
		var (
			p    *platNative
			m    *fakeMain
			told []bool
			tr   []int
		)
		check := func(has bool, c FocusCause) {
			if len(told) > 0 && told[len(told)-1] == has {
				t.Fatalf("run %d %v: told %v twice", i, tr, has)
			}
			told = append(told, has)
			switch {
			case has != p.owning():
				t.Fatalf("run %d %v: told %v, platform owns %v", i, tr, has, p.owning())
			case has && !p.lastAmb && c != p.want:
				t.Fatalf("run %d %v: gain told with %v, the act was %v", i, tr, c, p.want)
			case !has && c != FocusLost:
				t.Fatalf("run %d %v: loss told with %v", i, tr, c)
			}
		}
		var v *View
		v, p, m = truthView(t, r.Intn(2) == 0, check)
		p.setKey(r.Intn(2) == 0)
		drain(m)
		for range 20 {
			k := r.Intn(14)
			tr = append(tr, k)
			switch k {
			case 0:
				v.Blur()
			case 1:
				v.Focus()
			case 2:
				v.Restore()
			case 3:
				v.SetHidden(r.Intn(3) == 0)
			case 4:
				p.press()
			case 5:
				p.hostPress()
			case 6:
				p.setKey(!p.key)
			case 7:
				p.steal()
			case 8: // Gio's word changed: a trigger only
				v.focusMoved()
			case 9:
				m.turn()
			case 10: // the main thread runs one queued function
				m.mu.Lock()
				var f func()
				if len(m.queue) > 0 {
					f, m.queue = m.queue[0], m.queue[1:]
				}
				m.mu.Unlock()
				if f != nil {
					f()
				}
			case 11:
				p.refuse = !p.refuse
			case 12:
				drain(m)
				if got := len(told) > 0 && told[len(told)-1]; got != p.owning() {
					t.Fatalf("run %d %v: drained, told %v, platform owns %v", i, tr, told, p.owning())
				}
			case 13:
				v.SetFrame(0, 0, float32(r.Intn(2)*10), 10)
			}
		}
		// Whatever came before: shown, focused, the window key: told so.
		p.refuse = false
		v.SetFrame(0, 0, 10, 10)
		v.SetHidden(false)
		v.Focus()
		drain(m)
		p.setKey(true)
		drain(m)
		if !p.owning() || len(told) == 0 || !told[len(told)-1] || v.Focused() != true {
			t.Fatalf("run %d %v: platform owns %v, told %v", i, tr, p.owning(), told)
		}
		v.Close()
		drain(m)
		if told[len(told)-1] || v.Focused() {
			t.Fatalf("run %d %v: closed, told %v", i, tr, told)
		}
	}
}
