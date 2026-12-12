package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer 2 (h6): notes are stamped at the start of the frame after say
// (frame.go). Attacks: a note said inside a frame (a posted job, poll, a
// script step), idle wakeups for the note's end on clocks that are not the
// wall's, clocks that jump, two notes in a row.

type rev2h6Host struct {
	testHost
	inval int
	at    []time.Time
}

func (h *rev2h6Host) Invalidate()              { h.inval++ }
func (h *rev2h6Host) InvalidateAt(t time.Time) { h.at = append(h.at, t) }
func (h *rev2h6Host) reset()                   { h.inval, h.at = 0, nil }

type rev2h6Rig struct {
	t *testing.T
	w *Workspace
	h *rev2h6Host
	c *testCanvas
}

func rev2h6Open(t *testing.T) *rev2h6Rig {
	t.Helper()
	r := rev12bOpen(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"}, nil)
	return &rev2h6Rig{t: t, w: r.w, h: &rev2h6Host{}, c: &testCanvas{keep: true}}
}

// frame paints at now and says whether note was painted.
func (r *rev2h6Rig) frame(now time.Time, note string) bool {
	r.t.Helper()
	r.c.texts = r.c.texts[:0]
	r.h.reset()
	r.w.Frame(r.h, port.FrameInfo{Now: now, Size: port.Point{X: 1100, Y: 1400}, Scale: 2}, r.c, testShaper{W: 8})
	return slices.ContainsFunc(r.c.texts, func(s string) bool { return strings.Contains(s, note) })
}

// wakesFor says whether the last frame asked for a redraw at or after
// from, no later than to (a timed wake for the note's end).
func (r *rev2h6Rig) wakesFor(from, to time.Time) bool {
	for _, a := range r.h.at {
		if !a.Before(from) && !a.After(to) {
			return true
		}
	}
	return false
}

// BIG: a note said inside a frame, after the frame stamped notes (a job
// posted from another goroutine: a background file ready, a failed open;
// poll's notes) keeps a zero stamp for the rest of that frame: it is not
// painted, and the frame's end asks for no wake (f.Now - zero >= msgFor).
// In an idle window nothing paints it until the person next moves. Before
// h6 it was stamped time.Now(): painted this frame, its end woken.
func TestZZRev2H6NoteSaidInAFrameIsPaintedOrWoken(t *testing.T) {
	const note = "rev2h6 job note"
	r := rev2h6Open(t)
	now := time.Now()
	r.frame(now, note)
	r.w.post(func(port.Host) { r.w.say("%s", note) })
	painted := r.frame(now.Add(10*time.Millisecond), note)
	if !painted && r.h.inval == 0 && len(r.h.at) == 0 {
		t.Fatalf("a note said by a job in a frame: not painted, and no redraw asked (idle window: the note waits for the next input)")
	}
}

// The same through poll: the internal-error note (panicNote, a goroutine's
// panic) is said in the frame's poll.
func TestZZRev2H6PanicNoteInAFrameIsPaintedOrWoken(t *testing.T) {
	const note = "INTERNAL ERROR"
	r := rev2h6Open(t)
	now := time.Now()
	r.frame(now, note)
	r.w.mu.Lock()
	r.w.panicNote = true
	r.w.mu.Unlock()
	painted := r.frame(now.Add(10*time.Millisecond), note)
	if !painted && r.h.inval == 0 && len(r.h.at) == 0 {
		t.Fatalf("the internal-error note said in the frame's poll: not painted, and no redraw asked")
	}
}

// A note said between frames, on frame clocks ahead, behind and equal to
// the wall's: painted in the first frame after, still at 5.9 s, gone at
// 6 s; the frame that paints it asks a wake at its end and the frame
// after its end asks none for it.
func TestZZRev2H6NoteTimedOnAnyFrameClock(t *testing.T) {
	const note = "rev2h6 between frames"
	for _, off := range []time.Duration{0, 100 * time.Millisecond, 700 * time.Millisecond, 5 * time.Second, time.Minute, -time.Hour} {
		r := rev2h6Open(t)
		// (edited, R117 B 3b) the window without the keys: the file tab's
		// caret, focused once git's list gives way to the review (gitSwap's
		// syncFocus), asks blink wakes of its own, not the note's
		r.w.Event(r.h, port.FocusEvent{Focused: false})
		t0 := time.Now().Add(off)
		r.frame(t0, note)
		r.w.say("%s", note)
		at := t0.Add(50 * time.Millisecond)
		if !r.frame(at, note) {
			t.Errorf("offset %v: the note is not painted in the frame after say", off)
			continue
		}
		if !r.wakesFor(at.Add(msgFor), at.Add(msgFor)) {
			t.Errorf("offset %v: the painting frame asked no wake at the note's end %v (asked %v)", off, at.Add(msgFor), r.h.at)
		}
		if !r.frame(at.Add(msgFor-100*time.Millisecond), note) {
			t.Errorf("offset %v: the note is gone before its 6 s", off)
		}
		if r.frame(at.Add(msgFor), note) {
			t.Errorf("offset %v: the note is still painted at 6 s", off)
		}
		if r.wakesFor(at.Add(msgFor), at.Add(time.Hour)) {
			t.Errorf("offset %v: after the note's end a wake is still asked: %v", off, r.h.at)
		}
	}
}

// A clock that jumps back mid-note restarts the note; one that jumps
// ahead past 6 s ends it. Two notes in a row: the second has its own 6 s.
func TestZZRev2H6NoteClockJumpsAndTwoNotes(t *testing.T) {
	r := rev2h6Open(t)
	t0 := time.Now()
	r.frame(t0, "x")
	r.w.say("first rev2h6")
	r.frame(t0.Add(time.Second), "first rev2h6")
	back := t0.Add(-time.Hour)
	if !r.frame(back, "first rev2h6") {
		t.Fatal("clock back an hour mid-note: the note vanished")
	}
	if r.frame(back.Add(msgFor+time.Millisecond), "first rev2h6") {
		t.Fatal("clock back: the note did not end 6 s after the restamp")
	}
	r.w.say("second rev2h6")
	r.frame(back.Add(10*time.Second), "second rev2h6")
	r.w.say("third rev2h6")
	if !r.frame(back.Add(15*time.Second), "third rev2h6") {
		t.Fatal("the third note is not painted")
	}
	if !r.frame(back.Add(20*time.Second), "third rev2h6") {
		t.Fatal("the third note took the second's stamp: gone 5 s after it was said")
	}
	if r.frame(back.Add(15*time.Second).Add(time.Hour), "third rev2h6") {
		t.Fatal("clock ahead an hour: the third note is still painted")
	}
}
