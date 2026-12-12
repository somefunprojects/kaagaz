package ui

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// The walk's find-tint highlight (w.rv.here) must not linger after the agent
// order is cleared or replaced, nor after switching tabs via command/Show.
func TestZZNeonOrderHighlightClearsOnOrderChangeAndTabSwitch(t *testing.T) {
	hasHL := func(r *orderRig, tab *tab) bool {
		snap := tab.doc.Buf.Snapshot()
		for _, sp := range r.w.fileDecor(tab)(snap, 0, snap.Text().Len()) {
			if sp.Bg == r.w.th.Tints.Find {
				return true
			}
		}
		return false
	}
	t.Run("after_clear_order", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("notes.txt:21-26\n"); err != nil {
			t.Fatal(err)
		}
		r.wantSteps(CmdCallNext, "1/1 notes.txt:21-26 @21")
		tab := r.w.tabs["notes.txt"]
		if !hasHL(r, tab) {
			t.Fatal("expected highlight before clear")
		}
		if _, err := r.order("\n"); err != nil {
			t.Fatal(err)
		}
		r.frames()
		if hasHL(r, tab) {
			t.Fatal("highlight lingered after clearing the agent order")
		}
	})
	t.Run("after_replace_order", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("notes.txt:21-26\n"); err != nil {
			t.Fatal(err)
		}
		r.wantSteps(CmdCallNext, "1/1 notes.txt:21-26 @21")
		tab := r.w.tabs["notes.txt"]
		if !hasHL(r, tab) {
			t.Fatal("expected highlight before replace")
		}
		if _, err := r.order("notes.txt:5-6\n"); err != nil {
			t.Fatal(err)
		}
		r.frames()
		if hasHL(r, tab) {
			t.Fatal("old stop highlight lingered after replacing the agent order")
		}
	})
	t.Run("after_tab_switch", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("other.txt:1\n"); err != nil {
			t.Fatal(err)
		}
		r.step(CmdCallNext)
		r.s.until("context file", func() bool {
			return r.w.Focus() == "file" && r.w.cur != nil && r.w.cur.path == "other.txt"
		})
		r.frames()
		other := r.w.tabs["other.txt"]
		if !hasHL(r, other) {
			t.Fatal("expected highlight on context stop")
		}
		if _, err := r.show(wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: filepath.Join(r.root, "notes.txt")}}); err != nil {
			t.Fatal(err)
		}
		r.frames()
		if _, err := r.show(wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: filepath.Join(r.root, "other.txt")}}); err != nil {
			t.Fatal(err)
		}
		r.frames()
		if hasHL(r, other) {
			t.Fatal("highlight lingered on other.txt after switching tabs away and back")
		}
	})
}
