package front

// Passing guard tests for hover send on a rest (89be0c609).

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZRev2HoverSendWriteBetweenRest2And3 guards 5 rests with a write before
// rest 1 and a second write between rest 2 and rest 3 (2 walks, 2 sends, 5
// hovers), asking with Name:"Hello" and verifying distinct answers per write.
func TestZZRev2HoverSendWriteBetweenRest2And3(t *testing.T) {
	r := newSendRig(t)
	ask := func(want string) {
		t.Helper()
		text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: r.seen(t, "a.go"),
		})
		if err != nil || text != want || why != "" {
			t.Fatalf("hover: text=%q why=%q err=%v, want %q", text, why, err, want)
		}
	}

	r.edit(t, 0)
	r.fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"func Hello() int // v1"}}`)
	c0 := r.counts()
	ask("func Hello() int // v1")
	ask("func Hello() int // v1")
	r.since(t, c0, counts{walks: 1, sends: 1, hovers: 2})

	r.edit(t, 1)
	r.fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"func Hello() int // v2"}}`)
	ask("func Hello() int // v2")
	ask("func Hello() int // v2")
	ask("func Hello() int // v2")
	r.since(t, c0, counts{walks: 2, sends: 2, hovers: 5})
}

// TestZZRev2HoverSendTwoEditorsOneWorktreeAtOnce guards two editors (two
// services/handles) on one worktree sharing one Front sending at the same time
// after one write: both answer cleanly and only one didChangeWatchedFiles is
// sent between them.
func TestZZRev2HoverSendTwoEditorsOneWorktreeAtOnce(t *testing.T) {
	r := newSendRig(t)
	ws2, err := workspace.Open(context.Background(), r.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws2.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	h2 := r.fr.Handle(r.root, ModeGopls, nil)
	svc2 := lookup.New(ws2, h2)

	r.edit(t, 0)
	seenA := r.seen(t, "a.go")
	r.fk.set("hold", "")
	sends0 := fakeCount(r.fk, watched)

	type out struct {
		text, why string
		err       error
	}
	res1, res2 := make(chan out, 1), make(chan out, 1)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		tx, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenA,
		})
		res1 <- out{tx, why, err}
	}()
	go func() {
		defer wg.Done()
		tx, why, err := svc2.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenA,
		})
		res2 <- out{tx, why, err}
	}()

	r.waitInflight(t, 2)
	r.fk.unset("hold")
	wg.Wait()

	o1, o2 := <-res1, <-res2
	if o1.err != nil || o1.text != "func Hello() int" {
		t.Fatalf("editor 1: %+v", o1)
	}
	if o2.err != nil || o2.text != "func Hello() int" {
		t.Fatalf("editor 2: %+v", o2)
	}
	if s := fakeCount(r.fk, watched) - sends0; s != 1 {
		t.Fatalf("two editors on one worktree sent %d didChangeWatchedFiles, want 1", s)
	}
}

// TestZZRev2HoverSendOverlayBeforeSendRefuses guards that if an overlay opens
// in f.ov after the caller's dirty checks and before HoverSend enters send, the
// front refuses "unsaved buffer" with 0 file-change sends and 0 hover RPCs.
func TestZZRev2HoverSendOverlayBeforeSendRefuses(t *testing.T) {
	r := newSendRig(t)
	other := r.fr.Handle(r.root, ModeGopls, nil)
	r.edit(t, 0)
	if err := other.Open(filepath.Join(r.root, "b.go"), 1, "package a\n\nvar B = 1\n"); err != nil {
		t.Fatal(err)
	}
	waitFake(t, r.fk, "textDocument/didOpen", 1)
	sends0 := fakeCount(r.fk, watched)
	hovers0 := fakeCount(r.fk, "textDocument/hover")

	text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Seen: r.seen(t, "a.go"),
	})
	if err != nil || text != "" || why != "unsaved buffer" {
		t.Fatalf("overlay before send: text=%q why=%q err=%v, want silent %q", text, why, err, "unsaved buffer")
	}
	if s := fakeCount(r.fk, watched) - sends0; s != 0 {
		t.Fatalf("refused HoverSend sent %d didChangeWatchedFiles, want 0", s)
	}
	if hv := fakeCount(r.fk, "textDocument/hover") - hovers0; hv != 0 {
		t.Fatalf("refused HoverSend sent %d textDocument/hover, want 0", hv)
	}
}
