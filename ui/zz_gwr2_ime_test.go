package ui

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Attack: ui/frame.go ReplaceText increments w.keys++ and calls w.movedOn()
// before checking r.ime.EndedComposition(a, b). A platform late commit for an
// ended IME composition (e.g. a comment box composition ended by cmd-clicking
// a symbol in code) is not a key press (R91, frame.go:1394) yet cancels the
// pending lookup immediately.
func TestZZGWR2EndedIMECommitDoesNotDropLookup(t *testing.T) {
	r := newDefRig(t)
	var waitCtx context.Context
	r.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		waitCtx = ctx
		a := &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1)}
		r.asked <- a
		select {
		case v := <-a.answer:
			return v, nil
		case <-ctx.Done():
			return wire.LookupResult{}, ctx.Err()
		}
	})

	// Open a comment box and start an IME composition inside it.
	r.w.Run(r.h, CmdComment)
	r.frame()
	ti := r.w.TextInput()
	ti.ReplaceText(0, 0, "ab")
	ti.SetMarkedRange(0, 2)

	// Person cmd-clicks Helper in the code pane: this focuses code (ending the
	// box's composition in IMEGate) and starts a pending definition lookup.
	a := r.click("Helper")

	// Platform IME delivers the late commit for the ended box composition.
	// IMEGate classifies it as EndedComposition and drops it (no text typed).
	ti.ReplaceText(0, 2, "あ")
	ti.SetMarkedRange(-1, -1)
	r.frame()

	if waitCtx.Err() != nil {
		t.Fatalf("late commit of ended IME composition cancelled pending lookup: %v (msg=%q)", waitCtx.Err(), r.w.Message())
	}

	a.answer <- defAt("b.go")
	r.until("b.go landed after ended IME commit", func() bool { return r.w.Summary().File == "b.go" })
}
