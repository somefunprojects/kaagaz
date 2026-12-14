package front

// New contract tests for content-hash hover (Seen) and pre-walk readiness:
//   - agent write then tab reload: 0 walks/sends while unreloaded; 1 walk,
//     1 send and the new answer once reloaded;
//   - hover during a start under way: refused immediately without joining,
//     exactly 1 start, start undisturbed;
//   - rest while gopls is not running (cold, ModeIndex, StopNow): 0 walks
//     (limit L3's walks are gone).

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZRev3HoverAgentWriteThenTabReload guards the full flow after an agent's
// disk write: before the tab reloads (Seen = old hash), the rest is refused
// "not the text shown" with 0 walks and 0 sends; once the tab reloads
// (Seen = new hash), it makes 1 walk, 1 send, and returns the new answer;
// a follow-up rest answers as-is with 0 more walks and 0 more sends.
func TestZZRev3HoverAgentWriteThenTabReload(t *testing.T) {
	r := newSendRig(t)
	oldSeen := r.seen(t, "a.go")

	// Agent writes a new version to disk.
	r.edit(t, 0)
	newSeen := r.seen(t, "a.go")
	r.fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"func Hello() int // after agent write"}}`)

	c0 := r.counts()
	// Before reload: refused with 0 walks, 0 sends, 0 hovers.
	text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Seen: oldSeen,
	})
	if err != nil || text != "" || why != "not the text shown" {
		t.Fatalf("before reload: text=%q why=%q err=%v; want refused %q", text, why, err, "not the text shown")
	}
	r.since(t, c0, counts{})

	// After reload: 1 walk, 1 send, 1 hover, new answer.
	text, why, err = r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Seen: newSeen,
	})
	if err != nil || text != "func Hello() int // after agent write" || why != "" {
		t.Fatalf("after reload: text=%q why=%q err=%v; want new answer", text, why, err)
	}
	r.since(t, c0, counts{walks: 1, sends: 1, hovers: 1})

	// Follow-up rest: as-is, 0 more walks, 0 more sends.
	text, why, err = r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Seen: newSeen,
	})
	if err != nil || text != "func Hello() int // after agent write" || why != "" {
		t.Fatalf("follow-up rest: text=%q why=%q err=%v", text, why, err)
	}
	r.since(t, c0, counts{walks: 1, sends: 1, hovers: 2})
}

// TestZZRev3HoverDuringStartUnderWay guards that a hover (both on an unchanged
// file and on a reloaded changed file) during a gopls start under way is
// refused immediately without joining or walking, produces exactly 1 start,
// and leaves the start undisturbed so it finishes cleanly.
func TestZZRev3HoverDuringStartUnderWay(t *testing.T) {
	fk, root := newFake(t), newRepo(t)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 2, 5))
	fr := newHooked(t, fk.options())
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h1 := snap.Files["a.go"]
	h := fr.Handle(root, ModeGopls, nil)
	svc := lookup.New(ws, h)

	fk.set("holdinit", "")
	first := make(chan error, 1)
	go func() {
		_, err := svc.Lookup(context.Background(), lookup.Request{
			Kind: lookup.KindDef,
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		})
		first <- err
	}()
	waitFake(t, fk, "initialize", 1)

	walks0 := ws.Stats().Refreshes
	sends0 := fakeCount(fk, watched)
	hovers0 := fakeCount(fk, "textDocument/hover")

	askNow := func(step string, seen workspace.Blob) {
		t.Helper()
		type out struct {
			text, why string
			err       error
		}
		ch := make(chan out, 1)
		go func() {
			tx, why, err := svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
				Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
				Seen: seen,
			})
			ch <- out{tx, why, err}
		}()
		select {
		case res := <-ch:
			if res.err != nil || res.text != "" || (res.why != "gopls loading" && res.why != "gopls not running") {
				fk.unset("holdinit")
				<-first
				t.Fatalf("%s during start: text=%q why=%q err=%v; want refused gopls loading/not running", step, res.text, res.why, res.err)
			}
		case <-time.After(2 * time.Second):
			fk.unset("holdinit")
			<-first
			t.Fatalf("%s during start: hover joined the start instead of refusing", step)
		}
	}

	// Unchanged file during start.
	askNow("unchanged", h1)

	// Changed + reloaded file during start: must still refuse with 0 walks.
	v2 := srcA + "// edited during start\n"
	write(t, filepath.Join(root, "a.go"), v2)
	h2 := workspace.Blob(sha256.Sum256([]byte(v2)))
	askNow("reloaded", h2)

	if w := ws.Stats().Refreshes - walks0; w != 0 {
		fk.unset("holdinit")
		<-first
		t.Fatalf("hovers during start walked %d times; want 0", w)
	}
	if s, hv := fakeCount(fk, watched)-sends0, fakeCount(fk, "textDocument/hover")-hovers0; s != 0 || hv != 0 {
		fk.unset("holdinit")
		<-first
		t.Fatalf("hovers during start sent %d file changes and %d hovers; want 0, 0", s, hv)
	}

	// Start finishes undisturbed, exactly 1 start total.
	fk.unset("holdinit")
	if err := <-first; err != nil {
		t.Fatalf("start disturbed: %v", err)
	}
	if n := fakeCount(fk, "start"); n != 1 {
		t.Fatalf("%d starts, want 1", n)
	}
	// Follow-up hover once ready succeeds (first click loaded; second click clears any load sweep if needed).
	if _, err := svc.Lookup(context.Background(), lookup.Request{
		Kind: lookup.KindDef,
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
	}); err != nil {
		t.Fatal(err)
	}
	if text, why, err := svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Seen: h2,
	}); err != nil || text != "func Hello() int" {
		t.Fatalf("after start completed: text=%q why=%q err=%v", text, why, err)
	}
}

// TestZZRev3HoverNotRunningZeroWalks guards that a rest on a changed, reloaded
// file while gopls is not running (cold, ModeIndex, or after StopNow) makes 0
// walks, 0 starts, and 0 sends (limit L3's walks are gone).
func TestZZRev3HoverNotRunningZeroWalks(t *testing.T) {
	fk, root := newFake(t), newRepo(t)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 2, 5))
	fr := newHooked(t, fk.options())
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := fr.Handle(root, ModeGopls, nil)
	svc := lookup.New(ws, h)

	checkZeroWalks := func(step, src string, wantStarts int) {
		t.Helper()
		write(t, filepath.Join(root, "a.go"), src)
		seen := workspace.Blob(sha256.Sum256([]byte(src)))
		walks0 := ws.Stats().Refreshes
		sends0 := fakeCount(fk, watched)
		hovers0 := fakeCount(fk, "textDocument/hover")
		for i := range 3 {
			text, why, err := svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
				Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
				Seen: seen,
			})
			if err != nil || text != "" || why == "" || why == "not the text shown" || why == "changed since walked" {
				t.Fatalf("%s rest %d: text=%q why=%q err=%v; want silent refusal for gopls not ready", step, i, text, why, err)
			}
		}
		if w := ws.Stats().Refreshes - walks0; w != 0 {
			t.Fatalf("%s: walked %d times; want 0 (L3's walks are gone)", step, w)
		}
		if s, hv, st := fakeCount(fk, watched)-sends0, fakeCount(fk, "textDocument/hover")-hovers0, fakeCount(fk, "start"); s != 0 || hv != 0 || st != wantStarts {
			t.Fatalf("%s: sends=%d hovers=%d starts=%d; want 0, 0, %d", step, s, hv, st, wantStarts)
		}
	}

	// Cold (gopls never started).
	checkZeroWalks("cold", srcA+"// v2\n", 0)

	// Index mode.
	h.SetMode(ModeIndex)
	checkZeroWalks("index mode", srcA+"// v3\n", 0)

	// After gopls ran and was stopped with StopNow.
	h.SetMode(ModeGopls)
	for range 2 {
		if _, err := svc.Lookup(context.Background(), lookup.Request{
			Kind: lookup.KindDef,
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		}); err != nil {
			t.Fatal(err)
		}
	}
	waitStatus(t, h, StatusReady)
	h.StopNow()
	eventually(t, "stopped gopls exits", func() bool { return alive(fk) == 0 })
	checkZeroWalks("after StopNow", srcA+"// v4\n", 1)
}
