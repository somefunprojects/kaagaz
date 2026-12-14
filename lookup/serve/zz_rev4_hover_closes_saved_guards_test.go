package serve

// Review 4 passing guards for hoverRest / feed.run(true) after feed.goName removal:
//
//  a. Closures of unsaved buffers' overlays:
//     - Go buffer under a non-.go name (symlink link -> b.go) IS in f.bufs(), so
//       f.run(true) closes nothing (both fake gopls and real gopls v0.24.0).
//     - Concurrency window between f.bufs() returning empty and f.ov.Close(abs):
//       the pre-save overlay of a buffer that becomes unsaved in that window IS
//       closed, AND hoverRest's post-answer dirty() (serve.go:695) still refuses
//       the disk answer with "unsaved buffer" for any .go buffer.
//     - Mode-change block before the loop drops f.sent without calling Close
//       (and ModeOff returns without reading f.bufs()).
//     - Two editors sharing one worktree: neither editor's rest closes the
//       other's active unsaved overlay; an editor closing its own superseding
//       saved overlay marks the other editor Lost() so its next lookup resends.
//     - Real ui.Control.Unsaved() over a headless ui.Workspace: keystroke, save,
//       undo from saved state, failed save, reload/agent edit, and non-.go
//       unsaved file.
//  b. Answers from disk for an unsaved .go buffer:
//     - Every interleaving point (pre-slot, waiting on slot, between in-slot
//       dirty() and f.bufs(), after f.run(true) closes overlays and during
//       HoverAt, and after post-answer dirty()) for both hovered file (a.go)
//       and another .go file (b.go).
//     - front.GoRelevant on path shapes AS TYPED: a.go, dir/../b.go, /abs/b.go,
//       go.mod, go.sum, go.work, go.work.sum (all refused); b.go~, b.go\x00,
//       b.go\n (not Go files).
//  c. The removal itself:
//     - hoverFunc (no feed) and hoverRest(l, nil, nil, ...) behave identically
//       to base 741f5cd5e's hoverFunc (close nothing, refuse on open overlay or
//       unsaved Go buffer, answer clean disk hover, return nil on rooted).

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

type zzRev4GuardHoverHook struct {
	lookupwire.Lookups
	hv     lookupwire.Hover
	before func()
	after  func()
}

func (h *zzRev4GuardHoverHook) HoverAt(ctx context.Context, path string, line, col int, seen [32]byte) (string, string, error) {
	if h.before != nil {
		h.before()
	}
	text, why, err := h.hv.HoverAt(ctx, path, line, col, seen)
	if h.after != nil {
		h.after()
	}
	return text, why, err
}

type zzRev4CloseHookOv struct {
	inner interface {
		Open(string, int64, string) error
		Close(string) error
	}
	beforeClose func(abs string)
	closed      []string
}

func (o *zzRev4CloseHookOv) Open(path string, version int64, text string) error {
	return o.inner.Open(path, version, text)
}

func (o *zzRev4CloseHookOv) Close(path string) error {
	if o.beforeClose != nil {
		o.beforeClose(path)
	}
	o.closed = append(o.closed, path)
	return o.inner.Close(path)
}

func zzRev4Seen(t *testing.T, root, file string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		t.Fatal(err)
	}
	return filestore.Hash(sha256.Sum256(b))
}

// Guard a.4: With feed.goName gone, a Go buffer opened under a non-.go name
// (symlink link -> b.go) is still in f.bufs(), so f.run(true) closes NOTHING
// (both when link was already fed and when link was not yet fed) and the rest
// stays silent while an overlay is open. Runs on fake gopls and real gopls v0.24.0.
func TestZZRev4HoverClosesSavedGuardNonGoLinkClosesNothing(t *testing.T) {
	csBoth(t, func(t *testing.T, real bool) {
		for _, fedLink := range []bool{false, true} {
			name := "unsent_link"
			if fedLink {
				name = "fed_link"
			}
			t.Run(name, func(t *testing.T) {
				r := newCsRig(t, real)
				e := r.editor()
				e.warm()

				if err := os.Symlink("b.go", filepath.Join(r.root, "link")); err != nil {
					t.Fatal(err)
				}
				e.edit("c.go", csFiles["c.go"]+"// saved\n")
				if fedLink {
					e.edit("link", csB+"// unsaved via link\n")
				}
				e.click("a.go", 6)
				e.cleanOnly("c.go", csFiles["c.go"]+"// saved\n")
				if !fedLink {
					e.edit("link", csB+"// unsaved via link\n")
				}

				g0, c0 := e.gen(), r.counts()
				res := e.rest("a.go", 6)
				d, dg := r.counts().sub(c0), e.gen()-g0

				if d[4] != 0 || d[3] != 0 || d[6] != 0 || dg != 0 {
					t.Fatalf("rest with unsaved symlink closed/sent something: %v, gen +%d; want 0", d, dg)
				}
				if res.text != "" || res.why != "unsaved buffer" || res.err != nil {
					t.Fatalf("rest = (%q, %q, %v); want (\"\", \"unsaved buffer\", nil)", res.text, res.why, res.err)
				}
			})
		}
	})
}

// Guard a.2: Concurrency window inside f.run(true) between f.bufs() returning
// empty and f.ov.Close(abs) executing. Demonstrates that:
//   - when b.go becomes unsaved in that window, f.ov.Close(root/b.go) DOES run
//     (closing the old pre-save overlay from f.sent), AND
//   - hoverRest's post-answer check (serve.go:695) STILL refuses the disk
//     answer with "", "unsaved buffer", nil.
func TestZZRev4HoverClosesSavedGuardWindowBetweenBufsAndClose(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()

	// Feed b.go then save it so f.sent holds root/b.go while f.bufs() is empty.
	e.edit("b.go", csB+"// saved v1\n")
	e.click("a.go", 6)
	e.clean("b.go", csB+"// saved v1\n")

	// Intercept f.ov.Close: right after f.bufs() returned empty and right before
	// f.ov.Close(root/b.go) runs, make b.go unsaved with a new keystroke.
	var once sync.Once
	hook := &zzRev4CloseHookOv{
		inner: e.f.ov,
		beforeClose: func(abs string) {
			once.Do(func() {
				e.edit("b.go", csB+"// saved v1\n// new unsaved keystroke\n")
			})
		},
	}
	e.f.ov = hook

	res := e.rest("a.go", 6)
	if len(hook.closed) != 1 || hook.closed[0] != filepath.Join(r.root, "b.go") {
		t.Fatalf("expected window to reach Close(b.go); got closed=%v", hook.closed)
	}
	if res.text != "" || res.why != "unsaved buffer" || res.err != nil {
		t.Fatalf("post-answer dirty() failed to refuse after window close: text=%q why=%q err=%v; want \"\", \"unsaved buffer\", nil",
			res.text, res.why, res.err)
	}
}

// Guard a.3: Mode-change block before the loop drops f.sent without calling
// f.ov.Close (and ModeOff returns without calling f.bufs()).
func TestZZRev4HoverClosesSavedGuardModeChangeBeforeLoop(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()

	e.edit("c.go", csFiles["c.go"]+"// edited\n")
	e.click("a.go", 6)

	// Switch to ModeOff: front drops overlays; f.run(true) must clear f.sent
	// without calling f.bufs() or f.ov.Close.
	hook := &zzRev4CloseHookOv{inner: e.f.ov}
	e.f.ov = hook
	e.h.SetMode(front.ModeOff)

	e.mu.Lock()
	callsBefore := e.calls
	e.mu.Unlock()
	g0 := e.gen()
	e.restStep()
	e.mu.Lock()
	callsAfter := e.calls
	e.mu.Unlock()

	if callsAfter != callsBefore {
		t.Fatalf("ModeOff restStep called f.bufs() %d times; want 0", callsAfter-callsBefore)
	}
	if len(hook.closed) != 0 {
		t.Fatalf("ModeOff restStep called Close %v; want none", hook.closed)
	}
	if e.gen() != g0+1 {
		t.Fatalf("ModeOff restStep gen delta = %d; want 1", e.gen()-g0)
	}

	// Bounce ModeOff -> ModeGopls with clean buffers: f.sent was cleared, so
	// still 0 Close calls.
	e.clean("c.go", csFiles["c.go"]+"// edited\n")
	e.h.SetMode(front.ModeGopls)
	e.restStep()
	if len(hook.closed) != 0 {
		t.Fatalf("post-bounce restStep called Close %v; want none", hook.closed)
	}
}

// Guard a.5: Two editors sharing one worktree.
func TestZZRev4HoverClosesSavedGuardTwoEditors(t *testing.T) {
	t.Run("other_editor_unsaved_untouched", func(t *testing.T) {
		r := newCsRig(t, false)
		e1 := r.editor()
		e2 := r.editor()
		e1.warm()

		e1.edit("b.go", csB+"// e1 unsaved\n")
		e1.click("a.go", 6)

		c0 := r.counts()
		res := e2.rest("a.go", 6)
		d := r.counts().sub(c0)
		if d[4] != 0 {
			t.Fatalf("e2 rest closed %d overlays; want 0", d[4])
		}
		if res.text != "" || res.why != "unsaved buffer" || res.err != nil {
			t.Fatalf("e2 rest = (%q, %q, %v); want silent unsaved buffer", res.text, res.why, res.err)
		}
	})

	t.Run("e1_saved_does_not_close_e2_superseding_overlay", func(t *testing.T) {
		r := newCsRig(t, false)
		e1 := r.editor()
		e2 := r.editor()
		e1.warm()

		e1.edit("b.go", csB+"// e1 edit\n")
		e1.click("a.go", 6)
		e2.edit("b.go", csB+"// e2 superseding edit\n")
		e2.click("a.go", 6)

		// e1 saves b.go while e2 still has b.go unsaved (o.by == e2.h).
		e1.clean("b.go", csB+"// e1 edit\n")
		c0 := r.counts()
		res := e1.rest("a.go", 6)
		d := r.counts().sub(c0)
		if d[4] != 0 {
			t.Fatalf("e1 rest sent didClose (%d) for overlay owned by e2; want 0", d[4])
		}
		if res.text != "" || res.why != "unsaved buffer" || res.err != nil {
			t.Fatalf("e1 rest = (%q, %q, %v); want silent unsaved buffer", res.text, res.why, res.err)
		}
	})

	t.Run("e1_saved_closes_own_superseding_overlay_and_marks_e2_lost", func(t *testing.T) {
		r := newCsRig(t, false)
		e1 := r.editor()
		e2 := r.editor()
		e1.warm()

		e2.edit("b.go", csB+"// e2 edit\n")
		e2.click("a.go", 6)
		e1.edit("b.go", csB+"// e1 superseding edit\n")
		e1.click("a.go", 6)

		// e1 saves b.go (o.by == e1.h). e1's rest closes e1's own overlay and
		// marks e2 lost so e2's next lookup resends e2's unsaved text.
		e1.clean("b.go", csB+"// e1 superseding edit\n")
		c0 := r.counts()
		res := e1.rest("a.go", 6)
		d := r.counts().sub(c0)
		if d[4] != 1 {
			t.Fatalf("e1 rest didClose = %d; want 1 (closing e1's own overlay)", d[4])
		}
		if res.text == "" || res.why != "" || res.err != nil {
			t.Fatalf("e1 rest = (%q, %q, %v); want disk hover text for e1's clean workspace", res.text, res.why, res.err)
		}
		// e2's next click must re-open its unsaved b.go overlay.
		c1 := r.counts()
		e2.click("a.go", 6)
		r.waitFor(3, c1[3]+1)
	})
}

// Guard b.1: Every interleaving point where a .go buffer (either the hovered
// file a.go or another .go file b.go) becomes unsaved.
func TestZZRev4HoverClosesSavedGuardInterleavings(t *testing.T) {
	for _, target := range []string{"a.go", "b.go"} {
		edited := csFiles[target] + "// unsaved\n"
		t.Run(target+"/before_pre_slot", func(t *testing.T) {
			r := newCsRig(t, false)
			e := r.editor()
			e.warm()
			e.edit("c.go", csFiles["c.go"]+"// saved\n")
			e.click("a.go", 6)
			e.clean("c.go", csFiles["c.go"]+"// saved\n")

			e.edit(target, edited)
			c0 := r.counts()
			res := e.rest("a.go", 6)
			d := r.counts().sub(c0)
			if res.text != "" || res.why != "unsaved buffer" || res.err != nil {
				t.Fatalf("got (%q, %q, %v); want unsaved buffer", res.text, res.why, res.err)
			}
			if d[4] != 0 || d[2] != 0 {
				t.Fatalf("expected 0 closes and 0 hovers; got %v", d)
			}
		})

		t.Run(target+"/while_waiting_for_slot", func(t *testing.T) {
			r := newCsRig(t, false)
			e := r.editor()
			e.warm()

			inHover := make(chan struct{})
			releaseHover := make(chan struct{})
			var firstOnce sync.Once
			wrapped := &zzRev4GuardHoverHook{
				Lookups: e.l,
				hv:      e.l.(lookupwire.Hover),
				before: func() {
					firstOnce.Do(func() {
						close(inHover)
						<-releaseHover
					})
				},
			}
			h := hoverRest(wrapped, e.f, e.tr, e.unsaved)
			req := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello", Seen: zzRev4Seen(t, r.root, "a.go")}

			// Rest 1 acquires slot and blocks inside HoverAt.
			r1Done := make(chan struct{})
			go func() {
				defer close(r1Done)
				_, _, _ = h(context.Background(), req)
			}()
			<-inHover

			// Rest 2 passes pre-slot dirty() while clean, then blocks on slot.
			e.mu.Lock()
			c0 := e.calls
			e.mu.Unlock()
			type out struct {
				text, why string
				err       error
			}
			r2Ch := make(chan out, 1)
			go func() {
				text, why, err := h(context.Background(), req)
				r2Ch <- out{text, why, err}
			}()
			for end := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
				e.mu.Lock()
				n := e.calls
				e.mu.Unlock()
				if n >= c0+1 {
					break
				}
				if time.Now().After(end) {
					t.Fatal("rest 2 never passed pre-slot dirty()")
				}
			}

			// Make target unsaved while rest 2 waits on slot, then release rest 1.
			e.edit(target, edited)
			close(releaseHover)
			<-r1Done
			got := <-r2Ch
			if got.text != "" || got.why != "unsaved buffer" || got.err != nil {
				t.Fatalf("rest 2 got (%q, %q, %v); want unsaved buffer (in-slot dirty check)", got.text, got.why, got.err)
			}
		})

		t.Run(target+"/between_in_slot_and_bufs", func(t *testing.T) {
			r := newCsRig(t, false)
			e := r.editor()
			e.warm()
			e.edit("c.go", csFiles["c.go"]+"// saved\n")
			e.click("a.go", 6)
			e.clean("c.go", csFiles["c.go"]+"// saved\n")

			// Calls 1 (pre-slot) and 2 (in-slot) see clean; call 3 (f.run(true)'s
			// f.bufs()) sees target unsaved.
			e.mu.Lock()
			e.calls = 0
			e.hook = func(n int) {
				if n == 3 {
					e.bufs = []ui.Unsaved{{Path: target, Text: snap(edited)}}
				}
			}
			e.mu.Unlock()

			c0 := r.counts()
			res := e.rest("a.go", 6)
			d := r.counts().sub(c0)
			if d[4] != 0 {
				t.Fatalf("expected f.run(true) to close 0 overlays; got %d", d[4])
			}
			if res.text != "" || res.why != "unsaved buffer" || res.err != nil {
				t.Fatalf("got (%q, %q, %v); want unsaved buffer", res.text, res.why, res.err)
			}
		})

		t.Run(target+"/after_close_during_hover", func(t *testing.T) {
			r := newCsRig(t, false)
			e := r.editor()
			e.warm()
			e.edit("c.go", csFiles["c.go"]+"// saved\n")
			e.click("a.go", 6)
			e.clean("c.go", csFiles["c.go"]+"// saved\n")

			var once sync.Once
			wrapped := &zzRev4GuardHoverHook{
				Lookups: e.l,
				hv:      e.l.(lookupwire.Hover),
				before: func() {
					once.Do(func() { e.edit(target, edited) })
				},
			}
			h := hoverRest(wrapped, e.f, e.tr, e.unsaved)
			req := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello", Seen: zzRev4Seen(t, r.root, "a.go")}
			text, why, err := h(context.Background(), req)
			if text != "" || why != "unsaved buffer" || err != nil {
				t.Fatalf("post-answer dirty() failed to refuse: got (%q, %q, %v); want unsaved buffer", text, why, err)
			}
		})

		t.Run(target+"/after_post_answer_check_returns_text", func(t *testing.T) {
			// Once the post-answer dirty() check (serve.go:695) has returned
			// false, hoverRest returns the disk hover text (caller's UI guard is
			// out of scope).
			r := newCsRig(t, false)
			e := r.editor()
			e.warm()

			seenPostCheck := make(chan struct{})
			proceedReturn := make(chan struct{})
			e.mu.Lock()
			e.calls = 0
			e.hook = func(n int) {
				// 1: pre-slot, 2: in-slot, 3: f.bufs(), 4: post-answer dirty()
				if n == 4 {
					// Return clean from call 4; mutation happens immediately after
					// call 4 reads e.bufs (simulating unsaved after post-answer).
					close(seenPostCheck)
					<-proceedReturn
				}
			}
			e.mu.Unlock()

			type out struct {
				text, why string
				err       error
			}
			ch := make(chan out, 1)
			go func() {
				req := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello", Seen: zzRev4Seen(t, r.root, "a.go")}
				text, why, err := e.hover(context.Background(), req)
				ch <- out{text, why, err}
			}()
			<-seenPostCheck
			close(proceedReturn)
			got := <-ch
			e.edit(target, edited)
			if got.text == "" || got.why != "" || got.err != nil {
				t.Fatalf("got (%q, %q, %v); want hover text when unsaved happens after post-answer check", got.text, got.why, got.err)
			}
		})
	}
}

// Guard b.2: front.GoRelevant on typed path shapes, and hoverRest refusal for
// every .go / module file spelling GoRelevant accepts.
func TestZZRev4HoverClosesSavedGuardGoRelevantPaths(t *testing.T) {
	accepted := []string{
		"a.go",
		"sub/b.go",
		"dir/../b.go",
		"/abs/path/b.go",
		"go.mod",
		"sub/go.mod",
		"dir/../go.mod",
		"/abs/go.mod",
		"go.sum",
		"go.work",
		"go.work.sum",
	}
	notGo := []string{
		"b.go~",
		"b.go\x00",
		"b.go\n",
		"notes.md",
	}

	r := newCsRig(t, false)
	e := r.editor()
	e.warm()

	for _, p := range accepted {
		if !front.GoRelevant(p) {
			t.Errorf("front.GoRelevant(%q) = false; want true", p)
		}
		e.mu.Lock()
		e.bufs = []ui.Unsaved{{Path: p, Text: snap("package p\n")}}
		e.mu.Unlock()
		res := e.rest("a.go", 6)
		if res.text != "" || res.why != "unsaved buffer" || res.err != nil {
			t.Errorf("hoverRest with unsaved %q = (%q, %q, %v); want unsaved buffer", p, res.text, res.why, res.err)
		}
	}
	for _, p := range notGo {
		if front.GoRelevant(p) {
			t.Errorf("front.GoRelevant(%q) = true; want false", p)
		}
	}
}

// Guard c: hoverFunc (no feed) and hoverRest with f == nil behave identically to
// base 741f5cd5e's hoverFunc.
func TestZZRev4HoverClosesSavedGuardHoverFuncAndNilFeed(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()

	fnPlain := hoverFunc(e.l, e.unsaved)
	fnNilFeed := hoverRest(e.l, nil, nil, e.unsaved)

	// 1. Clean workspace, no overlays: both answer from disk.
	for name, fn := range map[string]func(context.Context, ui.DefRequest) (string, string, error){
		"hoverFunc":         fnPlain,
		"hoverRest_nilFeed": fnNilFeed,
	} {
		res := e.restWith(fn, "a.go", 6)
		if res.text == "" || res.why != "" || res.err != nil {
			t.Fatalf("%s clean: got (%q, %q, %v); want hover text", name, res.text, res.why, res.err)
		}
	}

	// 2. Saved overlay open: neither closes it, both stay silent ("unsaved buffer").
	e.edit("c.go", csFiles["c.go"]+"// saved\n")
	e.click("a.go", 6)
	e.clean("c.go", csFiles["c.go"]+"// saved\n")
	for name, fn := range map[string]func(context.Context, ui.DefRequest) (string, string, error){
		"hoverFunc":         fnPlain,
		"hoverRest_nilFeed": fnNilFeed,
	} {
		c0 := r.counts()
		res := e.restWith(fn, "a.go", 6)
		d := r.counts().sub(c0)
		if d[4] != 0 {
			t.Fatalf("%s with saved overlay closed %d overlays; want 0", name, d[4])
		}
		if res.text != "" || res.why != "unsaved buffer" || res.err != nil {
			t.Fatalf("%s with saved overlay: got (%q, %q, %v); want unsaved buffer", name, res.text, res.why, res.err)
		}
	}

	// 3. Unsaved omitted or nil: both refuse "unsaved buffer".
	for name, fn := range map[string]func(context.Context, ui.DefRequest) (string, string, error){
		"hoverFunc_omitted":         hoverFunc(e.l),
		"hoverFunc_nil":             hoverFunc(e.l, nil),
		"hoverRest_nilFeed_omitted": hoverRest(e.l, nil, nil),
		"hoverRest_nilFeed_nil":     hoverRest(e.l, nil, nil, nil),
	} {
		res := e.restWith(fn, "a.go", 6)
		if res.text != "" || res.why != "unsaved buffer" || res.err != nil {
			t.Fatalf("%s: got (%q, %q, %v); want unsaved buffer", name, res.text, res.why, res.err)
		}
	}

	// 4. Non-Hover Lookups (rooted): both return nil.
	rt := rooted{e.l, r.root, "sub/"}
	if hoverFunc(rt, e.unsaved) != nil {
		t.Fatalf("hoverFunc(rooted) != nil")
	}
	if hoverRest(rt, nil, nil, e.unsaved) != nil {
		t.Fatalf("hoverRest(rooted, nil, nil) != nil")
	}
}

type zzRev4FailStore struct {
	filestore.Local
	failSave atomic.Bool
}

func (s *zzRev4FailStore) Replace(ctx context.Context, name string, expect filestore.Expect, new filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if s.failSave.Load() {
		return filestore.Result{}, errors.New("injected save failure")
	}
	return s.Local.Replace(ctx, name, expect, new, content, opt)
}

// Guard a.1 + b (real ui.Control.Unsaved): drives a real headless ui.Workspace
// through keystroke, save, undo, failed save, agent disk write, and unsaved
// non-.go file, wired directly into feed + hoverRest.
func TestZZRev4HoverClosesSavedGuardRealControlUnsaved(t *testing.T) {
	r := newCsRig(t, false)
	if err := os.WriteFile(filepath.Join(r.root, "notes.md"), []byte("# notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := testgit.Command("", "init", "-q", r.root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}

	store := &zzRev4FailStore{}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	ag := fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle})
	w, err := ui.New(ui.Config{
		Root:   r.root,
		Store:  store,
		Font:   port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14},
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   ag,
		Strict: true,
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	ctl := ui.NewControl(w, wire.NewHub(nil))

	sf := textsurface.New(w, textsurface.Options{
		Cols: 80, Rows: 20, CellW: 8, CellH: 21,
		Palette: textsurface.PaletteOf(ui.ColorNames(w.Theme())),
	})
	pump := func(cond func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
			sf.Frame(time.Now())
			if cond() {
				sf.Frame(time.Now())
				return
			}
			if time.Now().After(end) {
				t.Fatalf("condition not met; msg=%q", w.Message())
			}
		}
	}
	pump(func() bool { return w.Document() != nil && !w.Busy() })

	// Wire feed + hoverRest directly to ctl.Unsaved.
	h := r.fr.Handle(r.root, front.ModeGopls, nil)
	t.Cleanup(h.Release)
	f := &feed{bufs: ctl.Unsaved, ov: h, mode: h.ModeNow, root: r.root}
	tr := &lookupwire.FedTracker{}
	l := lookupwire.NewFedTracked(offGate{lookup.New(r.ws, h), h}, tr, f.update)
	hover := hoverRest(l, f, tr, ctl.Unsaved)

	// Warm gopls with a click.
	if _, err := l.DefAt(context.Background(), "a.go", 6, 9, "Hello"); err != nil {
		t.Fatal(err)
	}
	rest := func() (string, string, error) {
		return hover(context.Background(), ui.DefRequest{
			Path: "a.go", Line: 6, Col: 9, Name: "Hello",
			Seen: zzRev4Seen(t, r.root, "a.go"),
		})
	}
	if text, why, err := rest(); text == "" || why != "" || err != nil {
		t.Fatalf("clean warm rest: (%q, %q, %v); want hover text", text, why, err)
	}

	// 1. Keystroke edit on a.go -> ctl.Unsaved() includes a.go -> hoverRest refuses.
	doc := w.Document()
	s0 := doc.Buf.Snapshot()
	end := s0.Text().Len()
	cs, err := change.New(end, change.Replace{Start: end, End: end, Text: "// edit1\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if u := ctl.Unsaved(); len(u) != 1 || u[0].Path != "a.go" {
		t.Fatalf("after keystroke: ctl.Unsaved() = %+v; want [a.go]", u)
	}
	// Feed a.go via click so an overlay is open.
	if _, err := l.DefAt(context.Background(), "a.go", 6, 9, "Hello"); err != nil {
		t.Fatal(err)
	}
	if text, why, err := rest(); text != "" || why != "unsaved buffer" || err != nil {
		t.Fatalf("after keystroke rest: (%q, %q, %v); want unsaved buffer", text, why, err)
	}

	// 2. Failed save -> d.Modified() stays true -> ctl.Unsaved() still includes a.go -> hoverRest refuses and closes nothing.
	store.failSave.Store(true)
	doc.Save(false)
	pump(func() bool { return doc.SaveFailure() != "" && !doc.Busy() })
	if !doc.Modified() || len(ctl.Unsaved()) != 1 {
		t.Fatalf("after failed save: Modified=%v Unsaved=%+v; want modified", doc.Modified(), ctl.Unsaved())
	}
	c0 := r.counts()
	if text, why, err := rest(); text != "" || why != "unsaved buffer" || err != nil {
		t.Fatalf("after failed save rest: (%q, %q, %v); want unsaved buffer", text, why, err)
	}
	if d := r.counts().sub(c0); d[4] != 0 {
		t.Fatalf("after failed save rest closed %d overlays; want 0", d[4])
	}

	// 3. Successful save -> ctl.Unsaved() empty -> rest closes overlay and answers.
	store.failSave.Store(false)
	doc.Save(false)
	pump(func() bool { return !doc.Modified() && !doc.Busy() })
	if u := ctl.Unsaved(); len(u) != 0 {
		t.Fatalf("after save: ctl.Unsaved() = %+v; want empty", u)
	}
	c0 = r.counts()
	if text, why, err := rest(); text == "" || why != "" || err != nil {
		t.Fatalf("after save rest: (%q, %q, %v); want hover text", text, why, err)
	}
	r.waitFor(4, c0[4]+1)

	// 4. Undo from saved state -> d.Modified() flips true -> ctl.Unsaved() includes a.go -> hoverRest refuses.
	if _, err := doc.Hist.Undo(view.Human); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if !doc.Modified() || len(ctl.Unsaved()) != 1 {
		t.Fatalf("after undo: Modified=%v Unsaved=%+v; want modified", doc.Modified(), ctl.Unsaved())
	}
	if text, why, err := rest(); text != "" || why != "unsaved buffer" || err != nil {
		t.Fatalf("after undo rest: (%q, %q, %v); want unsaved buffer", text, why, err)
	}

	// 5. Redo back to saved text -> clean again; agent disk edit -> clean doc
	// stays clean, hover with old Seen refuses "not the text shown".
	if _, err := doc.Hist.Redo(view.Human); err != nil {
		t.Fatalf("Redo: %v", err)
	}
	if doc.Modified() {
		t.Fatalf("after redo back to saved: Modified=true; want false")
	}

	// 6. Open a non-.go file (notes.md) in the real workspace, edit it so
	// ctl.Unsaved() lists notes.md; with a saved overlay on b.go open, a rest
	// step must close NOTHING (f.run(true) returns on notes.md).
	if err := w.Open(sf, "notes.md", nil); err != nil {
		t.Fatalf("Open notes.md: %v", err)
	}
	pump(func() bool { return w.Summary().File == "notes.md" && !w.Busy() })
	mdDoc := w.Document()
	ms0 := mdDoc.Buf.Snapshot()
	mend := ms0.Text().Len()
	mcs, err := change.New(mend, change.Replace{Start: mend, End: mend, Text: "unsaved note\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mdDoc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: ms0.Rev(), Changes: mcs}); err != nil {
		t.Fatal(err)
	}
	if u := ctl.Unsaved(); len(u) != 1 || u[0].Path != "notes.md" {
		t.Fatalf("with unsaved notes.md: ctl.Unsaved() = %+v; want [notes.md]", u)
	}
	// Seed a saved overlay on f.sent + front, then verify f.run(true) closes nothing.
	bAbs := filepath.Join(r.root, "b.go")
	if err := h.Open(bAbs, 1, csB+"// saved\n"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if f.sent == nil {
		f.sent = map[string]*buffer.Snapshot{}
	}
	f.sent[bAbs] = snap(csB + "// saved\n")
	f.mu.Unlock()
	c0 = r.counts()
	tr.Feed(func() (map[string]int64, uint64, []string) { return f.run(true) })
	time.Sleep(50 * time.Millisecond)
	if d := r.counts().sub(c0); d[4] != 0 {
		t.Fatalf("rest step with unsaved notes.md via real ctl.Unsaved closed %d overlays; want 0", d[4])
	}
	// Clean up notes.md and close b.go overlay before checking agent edit.
	if _, err := mdDoc.Hist.Undo(view.Human); err != nil {
		t.Fatalf("Undo notes.md: %v", err)
	}
	tr.Feed(func() (map[string]int64, uint64, []string) { return f.run(true) })
	r.waitFor(4, c0[4]+1)

	oldSeen := zzRev4Seen(t, r.root, "a.go")
	if err := os.WriteFile(filepath.Join(r.root, "a.go"), []byte(csT1), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, why, err := hover(context.Background(), ui.DefRequest{
		Path: "a.go", Line: 6, Col: 9, Name: "Hello", Seen: oldSeen,
	}); text != "" || why != "not the text shown" || err != nil {
		t.Fatalf("agent edit stale Seen: (%q, %q, %v); want not the text shown", text, why, err)
	}
}
