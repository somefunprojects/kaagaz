package front

import (
	"context"
	"testing"
	"time"
)

// Attack (gopls-keep): SetMode(ModeOff) or SetMode(ModeIndex) called while a
// query is in flight must still drop the worktree folder and stop gopls once
// the query ends ("Mode-off still drops at once"), without waiting for Idle.
func TestZZGK_ModeOffDuringInFlightQueryDropsAndStops(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode Mode
	}{
		{"off", ModeOff},
		{"index", ModeIndex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fk := newFake(t)
			o := fk.options()
			o.Idle = time.Hour
			fr := newHooked(t, o)
			root := newRepo(t)
			snap := snapOf(t, atCall(root).Path)
			h := fr.Handle(root, ModeGopls, nil)
			defer h.Release()

			if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil {
				t.Fatal(err)
			}

			fk.set("hold", "")
			done := make(chan error, 1)
			go func() {
				_, err := h.Definition(context.Background(), atCall(root), snap)
				done <- err
			}()
			waitFake(t, fk, "textDocument/definition", 2)

			h.SetMode(tc.mode)
			fk.unset("hold")
			<-done

			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if removed(fk, root) && alive(fk) == 0 {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatalf("after SetMode(%v) during in-flight query: folder removed=%v, alive=%d (want removed and 0 without waiting for Idle)", tc.mode, removed(fk, root), alive(fk))
		})
	}
}

// Attack (gopls-keep): SetMode(ModeOff) called while gopls is starting
// (initialize held) must stop gopls once the start ends, without waiting for
// Idle.
func TestZZGK_ModeOffDuringStartStopsGopls(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	snap := snapOf(t, atCall(root).Path)
	h := fr.Handle(root, ModeGopls, nil)
	defer h.Release()

	fk.set("holdinit", "")
	done := make(chan error, 1)
	go func() {
		_, err := h.Definition(context.Background(), atCall(root), snap)
		done <- err
	}()
	waitFake(t, fk, "initialize", 1)

	h.SetMode(ModeOff)
	fk.unset("holdinit")
	<-done

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if alive(fk) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("after SetMode(ModeOff) during start: alive=%d, want 0 without waiting for Idle", alive(fk))
}

// Attack (gopls-keep): Handle.Doing must return "" when the handle is in
// ModeIndex, ModeOff, or released, rather than reporting "starting" or
// "type-checking" while gopls is off for this editor.
func TestZZGK_DoingWhenNotInGoplsMode(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)

	hIdx := fr.Handle(root, ModeIndex, nil)
	defer hIdx.Release()
	if w, _ := hIdx.Doing(); w != "" {
		t.Fatalf("ModeIndex Doing() = %q, want empty", w)
	}

	hOff := fr.Handle(root, ModeOff, nil)
	defer hOff.Release()
	if w, _ := hOff.Doing(); w != "" {
		t.Fatalf("ModeOff Doing() = %q, want empty", w)
	}

	hRel := fr.Handle(root, ModeGopls, nil)
	hRel.Release()
	if w, _ := hRel.Doing(); w != "" {
		t.Fatalf("released Doing() = %q, want empty", w)
	}
}
