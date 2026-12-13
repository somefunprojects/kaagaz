package giosurface

import (
	"fmt"
	"image"
	"runtime"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

type zzRevRec struct {
	port.Client
	got []string
}

func (r *zzRevRec) Event(h port.Host, e port.Event) {
	switch e := e.(type) {
	case port.Stroke:
		if e.Key == port.KeyNone {
			r.got = append(r.got, fmt.Sprintf("M %v", e.Mods))
		} else {
			r.got = append(r.got, fmt.Sprintf("S %s %v", zzRevKeyName(e.Key, e.Rune), e.Mods))
		}
	case port.KeyRelease:
		r.got = append(r.got, fmt.Sprintf("K %s", zzRevKeyName(e.Key, e.Rune)))
	case port.FocusEvent:
		r.got = append(r.got, fmt.Sprintf("F %v", e.Focused))
	}
	r.Client.Event(h, e)
}

func zzRevKeyName(k port.Key, r rune) string {
	if k == port.KeyRune {
		return string(r)
	}
	if k == port.KeyEnter {
		return "Enter"
	}
	return fmt.Sprintf("key%d", k)
}

type zzRevSeam struct {
	s      *surface
	rec    *zzRevRec
	router input.Router
	ops    op.Ops
	now    time.Time
}

func newZZRevSeam(t *testing.T, hostKey func() bool) *zzRevSeam {
	t.Helper()
	ed := view.NewEditor(view.NewDocument("hello\n", buffer.Options{}), testFont)
	t.Cleanup(ed.Close)
	rec := &zzRevRec{Client: ed}
	gate := newWakeGate()
	gate.close() // no real app.Window; keep timed wakes silent
	s := &surface{
		client:   rec,
		renderer: newRenderer(false),
		inval:    gate,
		hostKey:  hostKey,
	}
	z := &zzRevSeam{s: s, rec: rec, now: time.Unix(1_700_000_000, 0)}
	z.frame()
	z.frame() // focused now
	rec.got = nil
	return z
}

func (z *zzRevSeam) frame() {
	z.ops.Reset()
	sz := image.Pt(400, 300)
	z.s.build(layout.Context{
		Ops:         &z.ops,
		Now:         z.now,
		Source:      z.router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
	}, z.now, sz)
	z.router.Frame(&z.ops)
}

// P4 (Q2): nothing else the client receives changes, including mods-only Strokes.
// When Cmd is already held before focus enters the view (e.g. Cmd-Tab back to
// the editor, so Gio's flagsChanged tracker w.lastMods is 0 in os_macos.go:688),
// pressing Return under Cmd sets s.mods = ModCommand. Releasing Cmd sends
// flagsChanged(0), which gio_onFlagsChanged drops (w.lastMods was already 0).
// On editor, Return's real key-up carried Modifiers=0 and cleared s.mods. Now
// keyhook_darwin.m replaces the key-up's modifiers with the press's (Cmd) and
// drain() ignores key-up modifiers on darwin (gio.go:697), leaving s.mods stuck
// at ModCommand; tapping Shift then emits bogus M 9 (Cmd+Shift) and M 8 (Cmd).
func TestZZRevStaleModsAfterNamedKeyChordRelease(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS: drain ignores key-up modifiers on darwin")
	}
	z := newZZRevSeam(t, nil)
	for _, ev := range []key.Event{
		{Name: key.NameReturn, Modifiers: key.ModCommand, State: key.Press},
		{Name: key.NameReturn, Modifiers: 0, State: key.Release},
		{Name: key.NameShift, Modifiers: key.ModShift, State: key.Press},
		{Name: key.NameShift, Modifiers: 0, State: key.Release},
	} {
		z.router.Queue(ev)
	}
	z.frame()
	z.frame()

	want := "[S Enter 8 K Enter M 1 M 0]"
	if got := fmt.Sprint(z.rec.got); got != want {
		t.Fatalf("P4 violated (stale s.mods after named-key chord release): client got %s, want %s", got, want)
	}
}

// P6 (Q6): when the view gives up the keyboard, the client must be told a
// KeyRelease for every key it got a Stroke for, BEFORE FocusEvent{Focused:false},
// leaving no unreleased key.
// Real sequence (os_macos.m:60-66, view_darwin.go:350, gio.go:381-398, 464-465,
// 800-818): on the main thread, keyDown queues key.Event{Press} into Gio's
// input.Router (waiting for the next FrameEvent). Before that FrameEvent runs,
// the window resigns key (embedded: DTVObserver resignedKey sets hostKey=false;
// standalone: GioWindowDelegate windowDidResignKey sends ConfigEvent{Focused:false},
// which handle() processes ahead of FrameEvent and calls tellFocus()). In both
// cases tellFocus() runs BEFORE drain(), flips toldFocus false while stroked is
// empty, and sends FocusEvent{Focused:false}. Then build() calls drain(), which
// delivers Stroke S+Cmd AFTER FocusEvent{Focused:false} and sets stroked["S"]=true;
// because toldFocus is already false, tellFocus() never sends KeyRelease S.
func TestZZRevFocusLossBeforeDrainLeavesKeyStuck(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS: P6 tellFocus key release")
	}
	for _, tc := range []struct {
		name  string
		embed bool
		leave func(z *zzRevSeam, hostKey *bool)
	}{
		{"standalone ConfigEvent before FrameEvent", false, func(z *zzRevSeam, _ *bool) {
			z.s.setPlatformFocus(false)
			z.s.tellFocus() // as surface.handle(ConfigEvent) does before FrameEvent
		}},
		{"embedded hostKey false before build()", true, func(_ *zzRevSeam, hostKey *bool) {
			*hostKey = false // as keyChanged() does on main thread before build()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hostKey := true
			var hk func() bool
			if tc.embed {
				hk = func() bool { return hostKey }
			}
			z := newZZRevSeam(t, hk)

			// 1. Key press queued in Gio's router before the next frame.
			z.router.Queue(key.Event{Name: "S", Modifiers: key.ModCommand, State: key.Press})
			// 2. Focus leaves before the frame drains that press.
			tc.leave(z, &hostKey)
			// 3. Frame runs (tellFocus then drain) + follow-up frame.
			z.frame()
			z.frame()

			want := "[S S 8 K S F false]"
			if got := fmt.Sprint(z.rec.got); got != want {
				t.Fatalf("P6 violated: focus left before queued press drained; client got %s, want %s (stroked left=%v)", got, want, z.s.stroked)
			}
		})
	}
}
