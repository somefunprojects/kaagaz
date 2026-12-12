//go:build darwin && !ios && giosurface_display

package giosurface

// A measurement, not a promise: what key events the client receives
// (Stroke, with key, rune, modifiers and Repeat; KeyRelease) when Command
// and S (or Enter; or Control and D) go down and up in the orders a hand makes, posted as AppKit gets
// real ones. It asserts only what the table needs to be trusted (a press
// of S reached the client in every row); the table is in the log. Needs a
// display:
//
//	go test -tags giosurface_display -run TestDisplayKeysReleaseMeasure -v ./backend/giosurface

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// krProbe records every key event the client is given.
type krProbe struct {
	*dprobe
	mu   sync.Mutex
	recs []string
}

func (p *krProbe) Event(h port.Host, e port.Event) {
	p.dprobe.Event(h, e)
	var c string
	switch e := e.(type) {
	case port.Stroke:
		if e.Key == port.KeyNone {
			c = "mods"
		} else {
			c = "Stroke " + krName(e.Key, e.Rune)
		}
		if m := krMods(e.Mods); m != "" {
			c += "+" + m
		} else if e.Key == port.KeyNone {
			c += "=0"
		}
		if e.Repeat {
			c += " (Repeat)"
		}
	case port.KeyRelease:
		c = "KeyRelease " + krName(e.Key, e.Rune)
	default:
		return
	}
	p.mu.Lock()
	p.recs = append(p.recs, c)
	p.mu.Unlock()
}

func krName(k port.Key, r rune) string {
	if k == port.KeyRune {
		return string(r)
	}
	return fmt.Sprintf("key%d", k)
}

func (p *krProbe) since(i int) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.recs[i:]...)
}

func (p *krProbe) n() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.recs) }

// krStep is one thing a hand does: Command down or up, or a key (S, or
// Enter when enter is set) down, held (an auto-repeat), or up, with
// Command held or not.
type krStep struct {
	cmdKey bool // Command itself (down: kind == krDown)
	kind   int
	cmd    bool // the key's event carries the modifier
	enter  bool
	ctrl   bool // the modifier is Control, the key D, in place of Command and S
}

func (s krStep) String() string {
	if s.cmdKey {
		m := map[bool]string{true: "cmd↓", false: "cmd↑"}[s.kind == krDown]
		if s.ctrl {
			m = "ctrl" + m[3:]
		}
		return m
	}
	k := map[int]string{krDown: "s↓", krRepeat: "s(rep)", krUp: "s↑"}[s.kind]
	if s.enter {
		k = "enter" + k[1:]
	}
	if s.ctrl {
		k = "d" + k[1:]
	}
	if s.cmd && s.ctrl {
		return "^" + k
	}
	if s.cmd {
		return "⌘" + k
	}
	return k
}

func TestDisplayKeysReleaseMeasure(t *testing.T) {
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): the key release measurement was NOT run")
	}
	const sec = time.Second
	var win uintptr
	onMainWait(func() { win = dthWindowNew(900, 600) })
	defer onMainWait(func() { dthWindowClose(win) })

	host := &hostSide{focus: map[string][]bool{}}
	pa := &krProbe{dprobe: newProbe("A")}
	a := NewView(pa, host.options("A", win))
	defer a.Close()
	a.SetFrame(100, 0, 600, 600)
	if !waitFor(5*sec, func() bool { return pa.snap().frames > 0 }) {
		t.Fatalf("no frames: err %v", a.Err())
	}
	a.Focus()
	na := nativePtr(a)
	if !waitFor(2*sec, func() bool {
		var fr uintptr
		onMainWait(func() { fr = dthFirstResponder(win) })
		return fr == na
	}) {
		t.Fatalf("the view did not take the keyboard")
	}

	cD := krStep{cmdKey: true, kind: krDown}
	cU := krStep{cmdKey: true, kind: krUp}
	s := func(kind int, cmd bool) krStep { return krStep{kind: kind, cmd: cmd} }
	e := func(kind int, cmd bool) krStep { return krStep{kind: kind, cmd: cmd, enter: true} }
	kD := krStep{cmdKey: true, kind: krDown, ctrl: true}
	kU := krStep{cmdKey: true, kind: krUp, ctrl: true}
	d := func(kind int, ctrl bool) krStep { return krStep{kind: kind, cmd: ctrl, ctrl: true} }
	seqs := []struct {
		name  string
		steps []krStep
	}{
		{"a", []krStep{cD, s(krDown, true), cU, s(krUp, false)}},
		{"b", []krStep{cD, s(krDown, true), s(krUp, true), cU}},
		{"plain", []krStep{s(krDown, false), s(krUp, false)}},
		// S held across Command's release: what its repeats bring.
		{"held", []krStep{cD, s(krDown, true), s(krRepeat, true), cU, s(krRepeat, false), s(krRepeat, false), s(krUp, false)}},
		// Held with Command throughout, let go under Command.
		{"heldb", []krStep{cD, s(krDown, true), s(krRepeat, true), s(krUp, true), cU}},
		// Enter is a named key: Gio passes its release with any modifiers,
		// so these rows tell AppKit's drop from Gio's filter.
		{"ea", []krStep{cD, e(krDown, true), cU, e(krUp, false)}},
		{"eb", []krStep{cD, e(krDown, true), e(krUp, true), cU}},
		{"eplain", []krStep{e(krDown, false), e(krUp, false)}},
		{"eheld", []krStep{e(krDown, false), e(krRepeat, false), e(krRepeat, false), e(krUp, false)}},
		// Control and D (port.ModCtrl on macOS; Super off it, where Ctrl is port.ModCmd).
		{"ca", []krStep{kD, d(krDown, true), kU, d(krUp, false)}},
		{"cb", []krStep{kD, d(krDown, true), d(krUp, true), kU}},
		// Enter held while Command goes down, let go under it.
		{"ecmd", []krStep{e(krDown, false), cD, e(krUp, true), cU}},
	}

	var table []string
	for _, sq := range seqs {
		time.Sleep(400 * time.Millisecond)
		start, text0 := pa.n(), pa.snap().text
		for _, st := range sq.steps {
			switch {
			case st.cmdKey:
				onMainWait(func() { krCmd(win, st.kind == krDown, st.ctrl) })
			case st.ctrl:
				onMainWait(func() { krKey(win, "d", 2, st.kind, map[bool]int{true: 2}[st.cmd]) })
			case st.enter:
				onMainWait(func() { krKey(win, "\r", 36, st.kind, map[bool]int{true: 1}[st.cmd]) })
			default:
				onMainWait(func() { krKey(win, "s", 1, st.kind, map[bool]int{true: 1}[st.cmd]) })
			}
			time.Sleep(80 * time.Millisecond)
		}
		time.Sleep(400 * time.Millisecond) // let the last events reach the client
		recs := pa.since(start)
		var steps []string
		for _, st := range sq.steps {
			steps = append(steps, st.String())
		}
		presses, releases := 0, 0
		for _, r := range recs {
			if strings.HasPrefix(r, "Stroke S") || strings.HasPrefix(r, "Stroke D") || strings.HasPrefix(r, "Stroke key") {
				presses++
			}
			if strings.HasPrefix(r, "KeyRelease") {
				releases++
			}
		}
		typed := len(pa.snap().text) - len(text0) // the editor's text grew by this: typed, not a Stroke
		line := fmt.Sprintf("%-6s %-40s -> %s   (presses %d, releases %d, typed %d)", sq.name, strings.Join(steps, " "), strings.Join(recs, ", "), presses, releases, typed)
		table = append(table, line)
		fmt.Println("KRTABLE " + line)
		if presses == 0 && typed == 0 {
			t.Errorf("%s: no press reached the client: the row measures nothing", sq.name)
		}
	}
	t.Log("Command and S, as the client receives them:\n" + strings.Join(table, "\n"))
}

func krMods(m port.Mods) string {
	var s []string
	for _, x := range []struct {
		m port.Mods
		n string
	}{{port.ModCtrl, "ctrl"}, {port.ModShift, "shift"}, {port.ModAlt, "alt"}, {port.ModCmd, "cmd"}} {
		if m&x.m != 0 {
			s = append(s, x.n)
		}
	}
	return strings.Join(s, "+")
}
