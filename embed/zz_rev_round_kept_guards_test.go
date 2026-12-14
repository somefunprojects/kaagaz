package embed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Guard: a late Open of the file already in front leaves the caret/selection
// untouched (not moved to the asked lines), does not take focus when unfocused,
// and keeps focus untouched when already focused (R96).
func TestZZRevRoundKeptGuardEmbedCaretNotMovedAndFocusKept(t *testing.T) {
	t.Run("unfocused_keeps_caret_and_focus", func(t *testing.T) {
		r, g := keptRig(t)
		selBefore := r.ed.State().Selection
		ev := lateOpenA(t, r, g, func(c port.Client, h port.Host) {
			c.Event(h, port.Stroke{Key: port.KeyRight})
		})
		if ev.Path != "a.go" || ev.Background {
			t.Fatalf("EvOpened %+v: want a.go with Background=false", ev)
		}
		if ev.Lines != (Lines{From: 3, To: 3}) {
			t.Fatalf("EvOpened.Lines=%+v, want {3 3} (what was asked)", ev.Lines)
		}
		if r.sf.Focused() || r.ed.Focused() {
			t.Fatal("late kept Open took focus from host")
		}
		// Caret stays on line 1 (KeyRight stays on line 1), NOT jumped to line 3.
		selAfter := r.ed.State().Selection
		if selAfter != (Lines{From: 1, To: 1}) || selAfter != selBefore {
			t.Fatalf("caret moved unexpectedly: before=%+v after=%+v (must stay on line 1, not line 3)", selBefore, selAfter)
		}
	})

	t.Run("already_focused_keeps_focus_and_caret", func(t *testing.T) {
		st := &revStatGateStore{memStore: newMemStore(map[string]string{
			"/mem/ws/a.go": sample,
			"/mem/ws/b.go": "b1\nb2\nb3\nb4\n",
		})}
		r := newRig(t, Options{Root: "/mem/ws", Store: st})
		if err := r.ed.Open("a.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "a.go opened and focused", func() bool {
			return len(r.h.seen(EvOpened)) == 1 && r.shown() == "a.go" && r.ed.Focused()
		})
		g := make(chan struct{})
		st.mu.Lock()
		st.statGates = map[string]chan struct{}{"/mem/ws/a.go": g}
		st.statOnce = map[string]bool{"/mem/ws/a.go": true}
		st.statCount = map[string]int{}
		st.mu.Unlock()

		selBefore := r.ed.State().Selection
		ev := lateOpenA(t, r, g, func(c port.Client, h port.Host) {
			c.Event(h, port.Stroke{Key: port.KeyRight})
		})
		if ev.Path != "a.go" || ev.Background {
			t.Fatalf("EvOpened %+v: want a.go with Background=false", ev)
		}
		if !r.ed.Focused() {
			t.Fatal("already-focused editor lost focus on late kept Open")
		}
		selAfter := r.ed.State().Selection
		if selAfter != (Lines{From: 1, To: 1}) || selAfter != selBefore {
			t.Fatalf("caret moved unexpectedly on already-focused editor: before=%+v after=%+v", selBefore, selAfter)
		}
	})

	t.Run("behind_review_ctrl_alt_shift_O_lands_at_asked_line", func(t *testing.T) {
		r, g := keptRig(t)
		if err := r.ed.Run(CmdReviewPane); err != nil {
			t.Fatal(err)
		}
		r.settle()
		ev := lateOpenA(t, r, g, func(c port.Client, h port.Host) {
			c.Event(h, port.Stroke{Key: port.KeyDown})
		})
		if !ev.Background {
			t.Fatalf("EvOpened %+v: want Background=true behind review", ev)
		}
		if m := r.message(); !strings.Contains(m, "a.go ready") {
			t.Fatalf("strip %q: want ready word", m)
		}
		r.sf.on(func(c port.Client, h port.Host) {
			c.Event(h, port.Stroke{Key: port.KeyRune, Rune: 'O', Mods: port.ModCtrl | port.ModAlt | port.ModShift})
		})
		r.settle()
		if f := r.wsFocus(); f != "file" || r.shown() != "a.go" {
			t.Fatalf("after ctrl-alt-shift-O: focus=%q shown=%q", f, r.shown())
		}
		sel := r.ed.State().Selection
		if sel != (Lines{From: 3, To: 3}) {
			t.Fatalf("after ctrl-alt-shift-O: selection=%+v, want {From:3 To:3}", sel)
		}
	})
}
