package front

// Builder's tests for the hash hover (t3/hover-hash-send): HoverReady's
// words per state, a fresh handle on a loaded worktree, and the two-editors
// guard without its double unset (TestZZRev2HoverSendTwoEditorsOneWorktreeAtOnce
// removes "hold" twice: an explicit unset and a deferred one).

import (
	"context"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestHoverReadyWords: the state's own refusal word, read from the folder
// (a handle made after the load is ready at once), "" once loaded.
func TestHoverReadyWords(t *testing.T) {
	fk, root := newFake(t), newRepo(t)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 2, 5))
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	if got := h.HoverReady(); got != "gopls not running" {
		t.Fatalf("cold: %q, want gopls not running", got)
	}
	h.SetMode(ModeIndex)
	if got := h.HoverReady(); got != lookup.ErrIndexOnly.Error() {
		t.Fatalf("index mode: %q, want %q", got, lookup.ErrIndexOnly.Error())
	}
	h.SetMode(ModeGopls)
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	svc := lookup.New(ws, h)
	click := func() error {
		_, err := svc.Lookup(context.Background(), lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: "a.go", Line: 5, Col: 9}})
		return err
	}
	fk.set("holdinit", "")
	first := make(chan error, 1)
	go func() { first <- click() }()
	waitFake(t, fk, "initialize", 1)
	eventually(t, "starting says loading", func() bool { return h.HoverReady() == "gopls loading" })
	fk.unset("holdinit")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := click(); err != nil { // the load's sweep sent
		t.Fatal(err)
	}
	waitStatus(t, h, StatusReady)
	eventually(t, "loaded says ready", func() bool { return h.HoverReady() == "" })
	h2 := fr.Handle(root, ModeGopls, nil)
	if got := h2.HoverReady(); got != "" {
		t.Fatalf("a handle made after the load: %q (status %q), want ready", got, h2.Status())
	}
	h.StopNow()
	eventually(t, "stopped gopls exits", func() bool { return alive(fk) == 0 })
	if got := h.HoverReady(); got != "gopls not running" {
		t.Fatalf("after StopNow: %q, want gopls not running", got)
	}
}

// TestHoverHashTwoEditorsOneWorktree is TestZZRev2HoverSendTwoEditorsOneWorktreeAtOnce
// with "hold" removed once: both editors answer, one didChangeWatchedFiles.
func TestHoverHashTwoEditorsOneWorktree(t *testing.T) {
	r := newSendRig(t)
	ws2, err := workspace.Open(context.Background(), r.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws2.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	svc2 := lookup.New(ws2, r.fr.Handle(r.root, ModeGopls, nil))
	r.edit(t, 0)
	seen := r.seen(t, "a.go")
	r.fk.set("hold", "")
	sends0 := fakeCount(r.fk, watched)
	type out struct {
		text, why string
		err       error
	}
	res := make([]out, 2)
	var wg sync.WaitGroup
	for i, svc := range []lookup.Service{r.svc, svc2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o := &res[i]
			o.text, o.why, o.err = svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{Pos: &lookup.Pos{Path: "a.go", Line: 5, Col: 9}, Seen: seen})
		}()
	}
	r.waitInflight(t, 2)
	r.fk.unset("hold")
	wg.Wait()
	for i, o := range res {
		if o.err != nil || o.text != "func Hello() int" {
			t.Fatalf("editor %d: %+v", i+1, o)
		}
	}
	if s := fakeCount(r.fk, watched) - sends0; s != 1 {
		t.Fatalf("two editors on one worktree sent %d didChangeWatchedFiles, want 1", s)
	}
}
