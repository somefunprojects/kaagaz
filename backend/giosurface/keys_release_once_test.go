package giosurface

import (
	"fmt"
	"runtime"
	"testing"

	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

// relRecorder writes down the key events the client gets: M a mods-only
// Stroke, S a Stroke, K a KeyRelease, F a FocusEvent (port.Mods as a number:
// 8 Cmd, 1 Shift).
type relRecorder struct {
	port.Client
	got []string
}

func (r *relRecorder) Event(h port.Host, e port.Event) {
	switch e := e.(type) {
	case port.Stroke:
		if e.Key == port.KeyNone {
			r.got = append(r.got, fmt.Sprintf("M %v", e.Mods))
		} else {
			r.got = append(r.got, fmt.Sprintf("S %c %v", e.Rune, e.Mods))
		}
	case port.KeyRelease:
		r.got = append(r.got, fmt.Sprintf("K %c", e.Rune))
	case port.FocusEvent:
		r.got = append(r.got, fmt.Sprintf("F %v", e.Focused))
	}
	r.Client.Event(h, e)
}

// On macOS drain tells a key-up once, only for a key the client got a
// Stroke for, with the modifiers held as it comes (the real key-up: Gio's,
// or the key hook's hand-over under Cmd, keyhook_darwin.m); a plain key's
// press is no Stroke and leaves no mark.
func TestKeyReleaseToldOnceForAStroke(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS: the key hook's key-up")
	}
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &relRecorder{Client: q.s.client}
	q.s.client = rec
	cmd := key.ModCommand
	for _, tc := range []struct {
		name string
		evs  []key.Event
		want string
	}{
		// cmd↓ s↓ cmd↑ s↑: the key-up comes after Command's, bare.
		{"cmd chord, cmd up first", []key.Event{
			{Name: key.NameCommand, Modifiers: cmd, State: key.Press},
			{Name: "S", Modifiers: cmd, State: key.Press},
			{Name: key.NameCommand, State: key.Release},
			{Name: "S", State: key.Release},
			{Name: key.NameShift, Modifiers: key.ModShift, State: key.Press},
			{Name: key.NameShift, State: key.Release},
		}, "[M 8 S S 8 M 0 K S M 1 M 0]"},
		// Cmd let go while the key repeats: the bare repeat is no Stroke.
		{"repeat after cmd", []key.Event{
			{Name: key.NameCommand, Modifiers: cmd, State: key.Press},
			{Name: "D", Modifiers: cmd, State: key.Press},
			{Name: key.NameCommand, State: key.Release},
			{Name: "D", State: key.Press},
			{Name: "D", State: key.Release},
		}, "[M 8 S D 8 M 0 K D]"},
		// A second key-up for the same press is not told.
		{"twice", []key.Event{
			{Name: "S", Modifiers: cmd, State: key.Press},
			{Name: "S", Modifiers: cmd, State: key.Release},
			{Name: "S", Modifiers: cmd, State: key.Release},
		}, "[S S 8 K S]"},
		// A key-up whose press never became a Stroke (a chord whose press
		// Gio did not make) is not told.
		{"no stroke", []key.Event{
			{Name: "C", Modifiers: cmd | key.ModAlt, State: key.Release},
		}, "[]"},
		// A typed letter: no Stroke, no KeyRelease; shifted or with Option too.
		{"typed", []key.Event{
			{Name: "A", State: key.Press},
			{Name: "A", State: key.Release},
			{Name: "A", Modifiers: key.ModShift, State: key.Press},
			{Name: "A", Modifiers: key.ModShift, State: key.Release},
			{Name: "E", Modifiers: key.ModAlt, State: key.Press},
			{Name: "E", State: key.Release},
		}, "[]"},
	} {
		rec.got = nil
		for _, e := range tc.evs {
			q.router.Queue(e)
		}
		q.frame()
		q.frame()
		if got := fmt.Sprint(rec.got); got != tc.want {
			t.Errorf("%s: client got %s, want %s", tc.name, got, tc.want)
		}
	}
}

// When the keyboard leaves the view, every key the client holds is let go
// (one KeyRelease each, in one order every time) before the FocusEvent; a
// late key-up for one of them is then nothing, whether it comes while the
// view is away or after the keyboard came back; the next press is a Stroke
// with its own KeyRelease.
func TestKeyReleaseAllAsTheKeyboardLeaves(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS: the key hook's key-up")
	}
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &relRecorder{Client: q.s.client}
	q.s.client = rec
	cmd := key.ModCommand
	press := func(n key.Name) { q.router.Queue(key.Event{Name: n, Modifiers: cmd, State: key.Press}) }
	up := func(n key.Name) { q.router.Queue(key.Event{Name: n, Modifiers: cmd, State: key.Release}) }
	focus := func(f bool) {
		q.s.setPlatformFocus(f)
		q.frame()
		q.frame()
	}
	for i := 0; i < 3; i++ { // the same order every run
		rec.got = nil
		press("S")
		press("A")
		q.frame()
		focus(false)
		up("S") // let go while away: nothing
		q.frame()
		focus(true)
		up("A") // let go after the keyboard came back: nothing
		press("S")
		up("S")
		q.frame()
		if got, want := fmt.Sprint(rec.got), "[S S 8 S A 8 K A K S F false F true S S 8 K S]"; got != want {
			t.Fatalf("run %d: client got %s, want %s", i, got, want)
		}
	}
}

// A Stroke told while the view does not have the keyboard is owed like any
// other: its key-up releases it (as would the keyboard's next change).
func TestKeyReleaseOwedWithoutTheKeyboardUntilItsKeyUp(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS: the key hook's key-up")
	}
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &relRecorder{Client: q.s.client}
	q.s.client = rec
	q.s.setPlatformFocus(false)
	q.frame()
	q.router.Queue(key.Event{Name: "S", Modifiers: key.ModCommand, State: key.Press})
	q.frame()
	q.router.Queue(key.Event{Name: "S", State: key.Release})
	q.frame()
	if got, want := fmt.Sprint(rec.got), "[F false S S 8 K S]"; got != want {
		t.Fatalf("client got %s, want %s", got, want)
	}
}
