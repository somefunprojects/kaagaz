package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

type gwr3Svc struct {
	fn func(ctx context.Context, r lookup.Request) (*lookup.Result, error)
}

func (s gwr3Svc) Lookup(ctx context.Context, r lookup.Request) (*lookup.Result, error) {
	return s.fn(ctx, r)
}

// Keys (rune, esc, paste, menuRun) during wait cancel the pending wait immediately.
func TestZZGWR3KeysDuringWaitEndImmediately(t *testing.T) {
	cases := []struct {
		name string
		act  func(r *defRig)
	}{
		{"KeyRune", func(r *defRig) { r.w.Event(r.h, port.Stroke{Key: port.KeyRune, Rune: 'x'}) }},
		{"KeyEscape", func(r *defRig) { r.w.Event(r.h, port.Stroke{Key: port.KeyEscape}) }},
		{"PasteEvent", func(r *defRig) { r.w.Event(r.h, port.PasteEvent{Text: "hi"}) }},
		{"menuRun", func(r *defRig) { r.w.menuRun(r.h, CmdSearch) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newDefRig(t)
			ctxCh := make(chan context.Context, 1)
			unblock := make(chan struct{})
			defer close(unblock)
			r.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
				ctxCh <- ctx
				r.asked <- &defAsked{name: q.Name}
				select {
				case <-ctx.Done():
					return wire.LookupResult{}, ctx.Err()
				case <-unblock:
					return wire.LookupResult{}, nil
				}
			})
			r.click("Helper")
			waitCtx := <-ctxCh

			tc.act(r)
			r.frame()

			select {
			case <-waitCtx.Done():
			case <-time.After(1 * time.Second):
				t.Fatalf("%s did not cancel pending wait", tc.name)
			}
		})
	}
}

// Close while a lookup is abandoned inside lookupwire (svc ignores ctx) must not
// block Close or race under -race when the abandoned goroutine finally finishes.
func TestZZGWR3CloseWhileLookupAbandonedInLookupwire(t *testing.T) {
	r := newDefRig(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	l := lookupwire.New(gwr3Svc{fn: func(_ context.Context, _ lookup.Request) (*lookup.Result, error) {
		once.Do(func() { close(entered) })
		<-release // ignores ctx, simulating a hung feed/gopls
		return &lookup.Result{Hits: []lookup.Hit{{}}}, nil
	}}, nil)
	r.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		return l.At(ctx, lookup.KindDef, q.Path, q.Line, q.Col, q.Name)
	})

	r.press(r.point("Helper"), port.ModCmd)
	r.frame()
	<-entered

	done := make(chan struct{})
	go func() {
		r.w.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("Workspace.Close blocked on abandoned lookupwire goroutine")
	}
	close(release)
	time.Sleep(20 * time.Millisecond)
}

// Late answer after timeout in ui: dropped, never lands in a later lookup's slot.
func TestZZGWR3TimeoutThenSecondLookupDropsLateAnswer(t *testing.T) {
	r := newDefRig(t)
	var mu sync.Mutex
	calls := 0
	release1 := make(chan struct{})
	l := lookupwire.New(gwr3Svc{fn: func(_ context.Context, q lookup.Request) (*lookup.Result, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			<-release1
			return &lookup.Result{
				Layer: index.LayerLanguageServer,
				Hits:  []lookup.Hit{{Hit: index.Hit{Path: "b.go", Line: 3, Col: 6, Group: index.GroupCode}}},
			}, nil
		}
		return &lookup.Result{}, nil
	}}, nil)

	// Wrap lookupwire with a short budget for call 1 to exercise the timeout path.
	r.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		if q.Name == "Helper" {
			return l.Def(ctx, wire.SymbolRequest{Name: q.Name, BudgetMS: 20})
		}
		asked := &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1)}
		r.asked <- asked
		return <-asked.answer, nil
	})

	r.press(r.point("Helper"), port.ModCmd)
	r.frame()
	r.until("timeout message shown", func() bool {
		return strings.Contains(r.w.Message(), lookup.NoteNotReady)
	})

	// Second lookup starts; release first lookup's abandoned goroutine now.
	a2 := r.click("Other")
	close(release1)
	time.Sleep(20 * time.Millisecond)
	r.frame()
	if !strings.Contains(r.w.Message(), "Other") {
		t.Fatalf("abandoned lookup disturbed second lookup's message: %q", r.w.Message())
	}
	a2.answer <- defAt("c.go")
	r.until("c.go landed", func() bool { return r.w.Summary().File == "c.go" })
}

// IME late-commit rule:
//  1. A real key typed during an active IME composition MUST still end the wait.
//  2. Attack: if an ended comment-box composition's range (0..20) happens to
//     include the code caret at the same offset (oldA == newA == 10) when
//     Selection() is read, IMEGate classifies a real key at 10..10 as
//     callEndedComp, so EndedComposition returns true and swallows the real key
//     without ending the pending lookup wait.
func TestZZGWR3RealKeyDuringIMECompositionEndsWait(t *testing.T) {
	// 1. Active composition in code pane: real key via ReplaceText ends wait.
	r := newDefRig(t)
	var waitCtx context.Context
	r.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		waitCtx = ctx
		r.asked <- &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1)}
		<-ctx.Done()
		return wire.LookupResult{}, ctx.Err()
	})
	r.click("Helper")

	ti := r.w.TextInput()
	pos := strings.Index(defSrc, "Helper")
	ti.ReplaceText(pos, pos, "a")
	r.frame()
	if waitCtx.Err() == nil {
		t.Fatal("real key during wait did not cancel lookup")
	}

	// Active composition started, then another key typed inside the marked range.
	r2 := newDefRig(t)
	var waitCtx2 context.Context
	r2.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		waitCtx2 = ctx
		r2.asked <- &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1)}
		<-ctx.Done()
		return wire.LookupResult{}, ctx.Err()
	})
	ti2 := r2.w.TextInput()
	r2.w.cur.ed.SelectRange(r2.h, pos, pos)
	r2.frame()
	a2, b2 := ti2.Selection()
	ti2.ReplaceText(a2, b2, "あ")
	ti2.SetMarkedRange(a2, a2+1)
	r2.frame()

	// Start lookup while composition exists, then type/commit inside active composition.
	r2.w.Run(r2.h, CmdDefinition)
	r2.frame()
	<-r2.asked
	ti2.ReplaceText(a2, a2+1, "亜")
	r2.frame()
	if waitCtx2.Err() == nil {
		t.Fatal("real key/commit inside active composition did not end wait")
	}

	// 2. Ended composition in comment box covering code caret offset (oldA == newA):
	// real key typed in code pane must NOT be swallowed as EndedComposition.
	r3 := newDefRigOf(t, map[string]string{
		"a.go": "package a\nfunc Helper() {}\n",
		"b.go": "package a\n",
	})
	var waitCtx3 context.Context
	r3.w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		waitCtx3 = ctx
		r3.asked <- &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1)}
		<-ctx.Done()
		return wire.LookupResult{}, ctx.Err()
	})

	// Helper's second letter in a.go is at offset 16. Create a 20-rune composition
	// in comment box with caret at 16, then cmd-click Helper (caret 16).
	r3.w.Run(r3.h, CmdComment)
	r3.frame()
	ti3 := r3.w.TextInput()
	ti3.ReplaceText(0, 0, "0123456789abcdef0123")
	ti3.SetMarkedRange(0, 20)
	ti3.SetSelection(16, 16)

	r3.click("Helper")
	// Platform reads Selection() on newly focused code pane (caret is 16 == oldA).
	ti3.Selection()
	// User types a real key 'z' in code pane at caret 16.
	ti3.ReplaceText(16, 16, "z")
	r3.frame()

	if waitCtx3.Err() == nil {
		t.Errorf("real key 'z' in code pane after ended comment-box composition (same caret offset 16 inside 0..20) failed to end lookup wait")
	}
}
