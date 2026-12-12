package ui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// Step is one step of a scripted session: input is fed as the backend would
// feed it, then the script waits for a condition and checks the result.
type Step struct {
	Name string
	// Do feeds input (nil: nothing).
	Do func(d *Driver) error
	// Until is waited for after Do, frame by frame (nil: the next frame).
	Until func(w *Workspace) bool
	// Check judges the state once Until holds.
	Check func(w *Workspace) error
	// Shot asks the runner for a picture of the frame that ends the step.
	Shot bool
}

// Driver feeds a workspace the events a backend would: strokes, typed text
// through the text-input client, presses and releases.
type Driver struct {
	W *Workspace
	H port.Host
}

// Key presses k with m and lets it go, as a person pressing a key once
// (the held-key rule, heldKeyEvent, needs the key-up a keyboard sends; a
// held key is the raw events, not the driver's).
func (d *Driver) Key(k port.Key, m port.Mods) { d.stroke(port.KeyEvent{Key: k, Mods: m}) }

func (d *Driver) stroke(s port.Stroke) {
	d.W.Event(d.H, s)
	d.W.Event(d.H, port.KeyRelease{Key: s.Key, Rune: s.Rune})
}

// Chord is a shortcut: cmd (and more) with a character key.
func (d *Driver) Chord(r rune, m port.Mods) {
	d.stroke(port.KeyEvent{Key: port.KeyRune, Rune: r, Mods: m | port.ModCmd})
}

// Press is the key spec names, as the key strip spells keys
// ("ctrl-alt-E", "alt-F5"); a spec ParseKey cannot read panics.
func (d *Driver) Press(spec string) {
	s, ok := ParseKey(spec)
	if !ok {
		panic("ui: Driver.Press: cannot read the key " + spec)
	}
	d.stroke(port.KeyEvent{Key: s.Key, Rune: s.Rune, Mods: s.Mods})
}

func (d *Driver) Keys(k port.Key, m port.Mods, n int) {
	for range n {
		d.Key(k, m)
	}
}

// Type inserts text as committed keyboard text arrives: it replaces the
// selection the text-input client reports.
func (d *Driver) Type(text string) {
	ti := d.W.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(min(a, b), max(a, b), text)
}

func (d *Driver) Click(p port.Point, clicks int) {
	d.W.Event(d.H, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: clicks})
	d.W.Event(d.H, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
}

// GoTo moves the file pane's caret to the start of the first occurrence of
// needle, with the keyboard alone: to the top, down by lines, right by
// characters.
func (d *Driver) GoTo(needle string) error {
	text := d.W.Text()
	i := strings.Index(text, needle)
	if i < 0 {
		return fmt.Errorf("%q is not in %s", needle, d.W.cur.path)
	}
	line := strings.Count(text[:i], "\n")
	col := utf8.RuneCountInString(text[strings.LastIndexByte(text[:i], '\n')+1 : i])
	d.Key(port.KeyUp, port.ModCmd)
	d.Keys(port.KeyDown, 0, line)
	d.Keys(port.KeyRight, 0, col)
	return nil
}

// Select selects the first occurrence of needle in the file pane with the
// keyboard.
func (d *Driver) Select(needle string) error {
	if err := d.GoTo(needle); err != nil {
		return err
	}
	d.Keys(port.KeyRight, port.ModShift, utf8.RuneCountInString(needle))
	return nil
}

// player runs a script inside the workspace's frames, so that the same
// script drives a headless test, an offscreen rendering and the real
// window: one transition per frame, the frame that ends a step paints its
// result.
type player struct {
	steps   []Step
	pace    time.Duration
	timeout time.Duration
	i       int
	started bool
	startAt time.Time
	nextAt  time.Time
	// under Workspace.mu: read from other goroutines
	done bool
	err  error
	shot string
}

// Play starts a script. pace is the pause between steps (0 for a test).
func (w *Workspace) Play(steps []Step, pace time.Duration) {
	w.script = &player{steps: steps, pace: pace, timeout: 20 * time.Second}
	w.wakeUp()
}

// ScriptState reports whether the script has ended, and its first failure.
// It is safe to call from any goroutine.
func (w *Workspace) ScriptState() (done bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.script == nil {
		return true, nil
	}
	return w.script.done, w.script.err
}

// TakeShot returns the name of the step the last frame completed, if it
// asked for a picture, and forgets it.
func (w *Workspace) TakeShot() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.script == nil {
		return ""
	}
	s := w.script.shot
	w.script.shot = ""
	return s
}

func (p *player) fail(w *Workspace, err error) {
	w.mu.Lock()
	p.done, p.err = true, fmt.Errorf("step %d %q: %w", p.i+1, p.steps[p.i].Name, err)
	w.mu.Unlock()
	w.say("DEMO SCRIPT FAILED at %q: %v", p.steps[p.i].Name, err)
}

func (p *player) tick(w *Workspace, h port.Host, now time.Time) {
	w.mu.Lock()
	done := p.done
	w.mu.Unlock()
	if done {
		return
	}
	if p.i >= len(p.steps) {
		w.mu.Lock()
		p.done = true
		w.mu.Unlock()
		return
	}
	st := p.steps[p.i]
	if !p.started {
		if now.Before(p.nextAt) {
			h.InvalidateAt(p.nextAt)
			return
		}
		p.started, p.startAt = true, now
		if st.Do != nil {
			if err := st.Do(&Driver{W: w, H: h}); err != nil {
				p.fail(w, err)
				return
			}
		}
		h.Invalidate()
		return
	}
	if st.Until != nil && !st.Until(w) {
		if now.Sub(p.startAt) > p.timeout {
			p.fail(w, fmt.Errorf("timed out waiting; summary %+v, message %q", w.Summary(), w.msg))
			return
		}
		h.InvalidateAt(now.Add(15 * time.Millisecond))
		return
	}
	if st.Check != nil {
		if err := st.Check(w); err != nil {
			p.fail(w, err)
			return
		}
	}
	w.mu.Lock()
	if st.Shot {
		p.shot = st.Name
	}
	p.i++
	p.started = false
	p.nextAt = now.Add(p.pace)
	if p.i >= len(p.steps) {
		p.done = true
	}
	w.mu.Unlock()
	h.Invalidate()
}
