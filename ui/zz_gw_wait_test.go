package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Attack: non-movement keys (bare modifiers, KeyRelease, scroll, focus, pointer)
// must NOT end a pending wait; real key presses (including printable text via
// TextInput().ReplaceText, which is how Gio delivers character typing on macOS)
// MUST end the wait at once.
func TestZZGWWaitKeyAndModifierAttacks(t *testing.T) {
	// 1. Bare modifiers, KeyRelease, Scroll, Focus, Pointer press must NOT cancel wait.
	r := newDefRig(t)
	a := r.click("Helper")
	ctxErr := make(chan error, 1)
	var lastCancel context.Context
	r.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		lastCancel = ctx
		asked := &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1), err: make(chan error, 1)}
		r.asked <- asked
		select {
		case v := <-asked.answer:
			return v, nil
		case <-ctx.Done():
			ctxErr <- ctx.Err()
			return wire.LookupResult{}, ctx.Err()
		}
	})
	// Withdraw first and start with ctx-observing DefFunc.
	r.w.Event(r.h, port.Stroke{Key: port.KeyRight})
	r.frame()
	a.answer <- wire.LookupResult{}
	r.frame()

	r.press(r.point("Helper"), port.ModCmd)
	r.frame()
	a = <-r.asked

	nonMove := []port.Event{
		port.Stroke{Key: port.KeyNone, Mods: port.ModShift},
		port.Stroke{Key: port.KeyNone, Mods: port.ModCmd},
		port.Stroke{Key: port.KeyNone, Mods: port.ModCtrl},
		port.Stroke{Key: port.KeyNone, Mods: port.ModAlt},
		port.Stroke{Key: port.KeyNone, Mods: port.ModCmd | port.ModShift},
		port.KeyRelease{Key: port.KeyRune, Rune: 'B'},
		port.FocusEvent{Focused: false},
		port.FocusEvent{Focused: true},
		port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 20}},
	}
	for _, ev := range nonMove {
		r.w.Event(r.h, ev)
		r.frame()
		if lastCancel.Err() != nil {
			t.Fatalf("non-movement event %#v ended wait prematurely: %v", ev, lastCancel.Err())
		}
		if r.w.defAt == nil || r.w.ended(r.w.defAt) {
			t.Fatalf("non-movement event %#v withdrew defAt", ev)
		}
	}

	// Answer now: must still land.
	a.answer <- defAt("b.go")
	r.until("b.go landed after non-movement events", func() bool { return r.w.Summary().File == "b.go" })

	// 2. Typing a printable character via TextInput().ReplaceText (Gio's key.EditEvent path)
	// MUST end the wait at once, just like a port.Stroke key press.
	r2 := newDefRig(t)
	var waitCtx context.Context
	r2.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		waitCtx = ctx
		asked := &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1)}
		r2.asked <- asked
		select {
		case v := <-asked.answer:
			return v, nil
		case <-ctx.Done():
			return wire.LookupResult{}, ctx.Err()
		}
	})
	a2 := r2.click("Helper")
	_ = a2
	// Simulate typing 'x' as Gio delivers key.EditEvent -> TextInput().ReplaceText.
	r2.w.TextInput().ReplaceText(0, 0, "x")
	r2.frame()
	if waitCtx.Err() == nil {
		t.Errorf("typing via TextInput().ReplaceText did not end the wait at once (ui/frame.go ReplaceText increments w.keys without calling movedOn())")
	}
}

// Attack: two lookups in a row where the first answers AFTER the second started
// (stale answer must never land or disturb the second lookup's wait).
func TestZZGWTwoLookupsInARowFirstAnswersLate(t *testing.T) {
	r := newDefRig(t)
	ctx1Ch := make(chan context.Context, 1)
	r.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		asked := &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1)}
		if q.Name == "Helper" {
			ctx1Ch <- ctx
		}
		r.asked <- asked
		// Deliberately ignore ctx cancellation for lookup 1 to simulate a late
		// answer arriving from gopls/remote after lookup 2 started.
		return <-asked.answer, nil
	})

	a1 := r.click("Helper")
	ctx1 := <-ctx1Ch
	a2 := r.click("Other")

	if ctx1.Err() == nil {
		t.Fatal("first lookup context was not cancelled when second lookup started")
	}

	// First lookup answers late with b.go AFTER second lookup started.
	a1.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: defAt("b.go").Groups}
	// Let frames drain.
	for range 5 {
		r.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if r.w.Summary().File != "a.go" {
		t.Fatalf("stale first answer landed and opened %q", r.w.Summary().File)
	}
	if !strings.Contains(r.w.Message(), "Other") || !strings.Contains(r.w.Message(), "waiting for gopls") {
		t.Fatalf("stale first answer overwrote second lookup's strip: %q", r.w.Message())
	}

	// Second lookup answers and lands on c.go.
	a2.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: defAt("c.go").Groups}
	r.until("c.go landed", func() bool { return r.w.Summary().File == "c.go" })
}

// Attack: Close while a lookup is waiting (run under -race).
func TestZZGWCloseWhileLookupWaits(t *testing.T) {
	r := newDefRig(t)
	waitCtxCh := make(chan context.Context, 1)
	unblock := make(chan struct{})
	defer close(unblock)
	r.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		waitCtxCh <- ctx
		select {
		case <-ctx.Done():
			return wire.LookupResult{}, ctx.Err()
		case <-unblock:
			return wire.LookupResult{}, nil
		}
	})
	r.press(r.point("Helper"), port.ModCmd)
	r.frame()
	waitCtx := <-waitCtxCh

	r.w.Close()
	select {
	case <-waitCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel pending lookup context")
	}
}

// Attack: remote server on an older build still sending LayerIndex answers.
// Verify UI guards: Impl refuses; Refs says "by name" and enforces R74;
// Def enforces R74 on unsaved files and labels by-name when Fallback is set.
func TestZZGWRemoteOldBuildIndexGuard(t *testing.T) {
	// 1. LookImpl with LayerIndex from an older remote server -> refused.
	r := newRefsRig(t, map[string]string{
		"a.go": "package a\n\ntype Shape interface{ M() }\n",
		"b.go": "package a\n\ntype Sq struct{}\nfunc (Sq) M() {}\n",
	})
	a := r.run(CmdImplementations, "Shape")
	a.answer <- wire.LookupResult{
		Layer:    wire.LayerIndex,
		Fallback: "gopls slow (>1s)",
		Groups:   []wire.HitGroup{{Count: 1, Hits: []wire.LookupHit{hit("b.go", 3, 6)}}},
	}
	r.until("impl refused", func() bool { return strings.Contains(r.w.Message(), "Find implementations needs gopls") })
	if r.w.Multibuffer() != nil || r.w.Summary().File != "a.go" {
		t.Fatalf("impl from older server's index landed: file=%q mb=%v", r.w.Summary().File, r.w.Multibuffer())
	}

	// 2. LookRefs with LayerIndex from older remote server -> says "by name, not by type" and refuses unsaved hits (R74).
	r2 := newRefsRig(t, map[string]string{
		"a.go": defSrc,
		"b.go": "package a\n\nfunc Helper() {}\n",
		"c.go": "package a\n\nvar _ = Helper\n",
	})
	r2.w.Open(r2.h, "b.go", nil)
	r2.until("b.go open", func() bool { return r2.w.tabs["b.go"] != nil })
	r2.w.tabs["b.go"].ed.ReplaceText(0, 0, "// unsaved\n")
	r2.w.Open(r2.h, "a.go", nil)
	r2.until("a.go shown", func() bool { return r2.w.Summary().File == "a.go" })
	a2 := r2.run(CmdReferences, "Helper")
	a2.answer <- wire.LookupResult{
		Layer:  wire.LayerIndex,
		Groups: []wire.HitGroup{{Count: 2, Hits: []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6, Stale: true}, {Path: "c.go", Line: 3, Col: 9}}}},
	}
	r2.until("refs landed", func() bool { return r2.w.Summary().File == "c.go" })
	if msg := r2.w.Message(); !strings.Contains(msg, "by name, not by type") || !strings.Contains(msg, "1 not shown: unsaved") {
		t.Fatalf("remote index Refs missing guard/label: %q", msg)
	}

	// 3. LookDef with LayerIndex from older remote server into unsaved target -> refused (R74).
	r3 := newDefRig(t)
	r3.w.Open(r3.h, "b.go", nil)
	r3.until("b.go open", func() bool { return r3.w.tabs["b.go"] != nil })
	r3.w.tabs["b.go"].ed.ReplaceText(0, 0, "// unsaved\n")
	r3.w.Open(r3.h, "a.go", nil)
	r3.until("a.go shown", func() bool { return r3.w.Summary().File == "a.go" })
	a3 := r3.click("Helper")
	a3.answer <- wire.LookupResult{
		Layer:  wire.LayerIndex,
		Groups: []wire.HitGroup{{Count: 1, Hits: []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6, Stale: true}}}},
	}
	r3.until("R74 refused", func() bool { return strings.Contains(r3.w.Message(), "not shown: unsaved") })
	if r3.w.Summary().File != "a.go" {
		t.Fatalf("remote index Def landed into unsaved b.go: %q", r3.w.Summary().File)
	}
}
