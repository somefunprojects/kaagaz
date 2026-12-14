package serve

// Round-2 review failing tests for hover send on a rest (89be0c609).
//
// Findings covered:
//  1. TestZZRev2HoverSlotCancelledWhileDirtyReturnsCanceled (SMALL): hoverFunc
//     guards its pre-slot dirty() check with ctx.Err() == nil ("a cancelled
//     context: the service says so"), but its post-slot dirty() check omits
//     ctx.Err() == nil. When ctx is already cancelled and dirty() is true,
//     select picks case slot <- struct{}{}: ~50% of the time and returns
//     ("", "unsaved buffer", nil) instead of context.Canceled.
//  2. TestZZRev2HoverRealGoplsImportStringPassesIdentAt (BIG): tested against
//     real gopls. index.IdentAt does not check token class (code vs string/
//     comment). When disk replaces `var X = fmt` with `import "fmt"` at line 4
//     col 9, IdentAt returns "fmt" inside the string literal and real gopls
//     returns `package fmt` hover text instead of refusing.
//  3. TestZZRev2HoverRealGoplsShadowedSameNameUnderCleanTab (BIG): tested
//     against real gopls. When disk shadows Hello under an unreloaded clean tab
//     (func Hello() int -> func param Hello string at the same line/col), leg 2
//     refreshes, last.Unchanged checks against the new snapshot, IdentAt sees
//     "Hello", and LookupHover returns `var Hello string` for a tab showing
//     `func Hello() int`.

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// countHoverSend wraps a *front.Handle via embedding (preserving every method
// the handle implements) and counts HoverSend calls (leg 2 sends).
type countHoverSend struct {
	*front.Handle
	sends atomic.Int32
}

func (c *countHoverSend) HoverSend(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (string, error) {
	c.sends.Add(1)
	return c.Handle.HoverSend(ctx, at, snap)
}

func warmRealHover(t *testing.T, r *fastRepo, hover func(context.Context, ui.DefRequest) (string, string, error), at ui.DefRequest, wantSub string) {
	t.Helper()
	ctx := context.Background()
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(150 * time.Millisecond) {
		if _, err := r.l.DefAt(ctx, at.Path, at.Line, at.Col, at.Name); err != nil {
			t.Fatal(err)
		}
		text, why, err := hover(ctx, at)
		if err == nil && strings.Contains(text, wantSub) {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("warm hover: text=%q why=%q err=%v, want substring %q", text, why, err, wantSub)
		}
	}
}

// TestZZRev2HoverSlotCancelledWhileDirtyReturnsCanceled proves that hoverFunc's
// post-slot dirty() check lacks ctx.Err() == nil, so an already-cancelled
// context with an unsaved Go buffer returns ("", "unsaved buffer", nil) instead
// of context.Canceled whenever select chooses the free slot branch.
func TestZZRev2HoverSlotCancelledWhileDirtyReturnsCanceled(t *testing.T) {
	spy := &spyHoverLookups{
		isDirty: func() bool { return true },
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	unsaved := func() []ui.Unsaved {
		return []ui.Unsaved{{Path: "b.go", Text: snap("package p\n// unsaved\n")}}
	}
	hover := hoverFunc(spy, unsaved)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	for i := range 64 {
		text, why, err := hover(ctx, slotAt)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("SMALL (post-slot dirty ignores cancelled ctx): iter %d got text=%q why=%q err=%v, want context.Canceled", i, text, why, err)
		}
	}
}

// TestZZRev2HoverRealGoplsImportStringPassesIdentAt (finding 3) runs against
// real gopls: v1 has `var fmt = 42; var X = fmt` at 4:9; disk changes to v2
// where 4:9 is inside `import "fmt"`. With the tab NOT reloaded (Seen = v1),
// three rests in a row are refused "not the text shown" with 0 walks and 0
// sends. Once the tab reloads (Seen = v2), a rest walks once, sends once, and
// returns gopls's answer for the new text (`package fmt`).
func TestZZRev2HoverRealGoplsImportStringPassesIdentAt(t *testing.T) {
	v1 := "package p\n\nvar fmt = 42\nvar X = fmt\n"
	v2 := "package p\n\n// moved\nimport \"fmt\"\n\nvar _ = fmt.Println\n"
	h1 := filestore.Hash(sha256.Sum256([]byte(v1)))
	h2 := filestore.Hash(sha256.Sum256([]byte(v2)))

	r := newFastRepo(t, map[string]string{"go.mod": afMod, "a.go": v1})
	cs := &countHoverSend{Handle: r.h}
	r.l = lookupwire.NewFedTracked(offGate{lookup.New(r.ws, cs), r.h}, &lookupwire.FedTracker{}, nil)
	hover := hoverFunc(r.l, func() []ui.Unsaved { return nil })
	at1 := ui.DefRequest{Path: "a.go", Line: 4, Col: 9, Name: "fmt", Seen: h1}
	at2 := ui.DefRequest{Path: "a.go", Line: 4, Col: 9, Name: "fmt", Seen: h2}

	warmRealHover(t, r, hover, at1, "var fmt int")

	r.put("a.go", v2)
	walks0 := r.ws.Stats().Refreshes
	sends0 := cs.sends.Load()
	for i := range 3 {
		text, why, err := hover(context.Background(), at1)
		if err != nil || text != "" || why != "not the text shown" {
			t.Fatalf("unreloaded rest %d: text=%q why=%q err=%v; want refused %q", i+1, text, why, err, "not the text shown")
		}
	}
	if w, s := r.ws.Stats().Refreshes-walks0, cs.sends.Load()-sends0; w != 0 || s != 0 {
		t.Fatalf("3 unreloaded rests did %d walks and %d sends; want 0, 0", w, s)
	}

	text, why, err := hover(context.Background(), at2)
	if err != nil || why != "" || !strings.Contains(text, "package fmt") {
		t.Fatalf("reloaded rest: text=%q why=%q err=%v; want package fmt", text, why, err)
	}
	if w, s := r.ws.Stats().Refreshes-walks0, cs.sends.Load()-sends0; w != 1 || s != 1 {
		t.Fatalf("reloaded rest did %d walks and %d sends; want 1, 1", w, s)
	}
}

// TestZZRev2HoverRealGoplsShadowedSameNameUnderCleanTab (finding 4) runs
// against real gopls: v1 has `_ = Hello()` calling func Hello() int at 6:6;
// disk v2 shadows Hello with parameter `Hello string` at 6:6. With the tab NOT
// reloaded (Seen = v1), three rests in a row are refused "not the text shown"
// with 0 walks and 0 sends. Once the tab reloads (Seen = v2), a rest walks
// once, sends once, and returns gopls's answer for the new text (`Hello string`).
func TestZZRev2HoverRealGoplsShadowedSameNameUnderCleanTab(t *testing.T) {
	v1 := "package p\n\nfunc Hello() int { return 1 }\n\nfunc f() {\n\t_ = Hello()\n}\n"
	v2 := "package p\n\nfunc Hello() int { return 1 }\n\nfunc f(Hello string) {\n\t_ = Hello\n}\n"
	h1 := filestore.Hash(sha256.Sum256([]byte(v1)))
	h2 := filestore.Hash(sha256.Sum256([]byte(v2)))

	r := newFastRepo(t, map[string]string{"go.mod": afMod, "a.go": v1})
	cs := &countHoverSend{Handle: r.h}
	r.l = lookupwire.NewFedTracked(offGate{lookup.New(r.ws, cs), r.h}, &lookupwire.FedTracker{}, nil)
	hover := hoverFunc(r.l, func() []ui.Unsaved { return nil })
	at1 := ui.DefRequest{Path: "a.go", Line: 6, Col: 6, Name: "Hello", Seen: h1}
	at2 := ui.DefRequest{Path: "a.go", Line: 6, Col: 6, Name: "Hello", Seen: h2}

	warmRealHover(t, r, hover, at1, "func Hello() int")

	r.put("a.go", v2)
	walks0 := r.ws.Stats().Refreshes
	sends0 := cs.sends.Load()
	for i := range 3 {
		text, why, err := hover(context.Background(), at1)
		if err != nil || text != "" || why != "not the text shown" {
			t.Fatalf("unreloaded rest %d: text=%q why=%q err=%v; want refused %q", i+1, text, why, err, "not the text shown")
		}
	}
	if w, s := r.ws.Stats().Refreshes-walks0, cs.sends.Load()-sends0; w != 0 || s != 0 {
		t.Fatalf("3 unreloaded rests did %d walks and %d sends; want 0, 0", w, s)
	}

	text, why, err := hover(context.Background(), at2)
	if err != nil || why != "" || !strings.Contains(text, "Hello string") || strings.Contains(text, "func Hello() int") {
		t.Fatalf("reloaded rest: text=%q why=%q err=%v; want Hello string (not func Hello() int)", text, why, err)
	}
	if w, s := r.ws.Stats().Refreshes-walks0, cs.sends.Load()-sends0; w != 1 || s != 1 {
		t.Fatalf("reloaded rest did %d walks and %d sends; want 1, 1", w, s)
	}
}
