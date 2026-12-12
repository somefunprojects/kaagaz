package front

// R49a's second process, through the service: while another front holds
// the repo's lock, def and refs answer from the index by name (the
// status says elsewhere, rename stays refused); once the holder exits, the
// next question takes the lock and starts gopls. One front with two
// editors never walks.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

func serviceOf(t *testing.T, h *Handle, root string) lookup.Service {
	t.Helper()
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	return lookup.New(ws, h)
}

func lookOK(t *testing.T, svc lookup.Service, r lookup.Request) *lookup.Result {
	t.Helper()
	r.Budget = 20 * time.Second
	res, err := svc.Lookup(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// helloDef: the index's definition of Hello (a.go:3:6), by the other window.
func helloDef(res *lookup.Result) bool {
	return res.Layer == index.LayerIndex && res.Fallback == lookup.ErrElsewhere.Error() && len(res.Hits) == 1 &&
		res.Hits[0].Path == "a.go" && res.Hits[0].Line == 3 && res.Hits[0].Col == 6
}

func waitStatus(t *testing.T, h *Handle, want Status) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if h.Status() == want {
			return
		}
	}
	t.Fatalf("status %q, want %q", h.Status(), want)
}

func TestZZElsewhereWalkThenTakeOver(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	o := fk.options()
	o.LockDir = realTemp(t)
	one, two := newHooked(t, o), newHooked(t, o)
	one.answer(t, atCall(root)) // the first process holds the repo's gopls
	h := two.Handle(root, ModeGopls, nil)
	defer h.Release()
	svc := serviceOf(t, h, root)
	at := &lookup.Pos{Path: "a.go", Line: 5, Col: 9}

	if res := lookOK(t, svc, lookup.Request{Kind: lookup.KindDef, Name: "Hello"}); !helloDef(res) {
		t.Fatalf("kgz def: %+v", res)
	}
	waitStatus(t, h, StatusElsewhere)
	if res := lookOK(t, svc, lookup.Request{Kind: lookup.KindDef, Pos: at, Name: "Hello"}); !helloDef(res) {
		t.Fatalf("walk-first click: %+v", res)
	}
	begun := time.Now()
	res, conf, err := svc.(lookup.Fast).LookupFast(context.Background(), lookup.Request{Kind: lookup.KindDef, Pos: at, Name: "Hello", Budget: 20 * time.Second})
	if err != nil || conf != nil || !helloDef(res) || res.Notes[len(res.Notes)-1] != lookup.NoteWalkedElsewhere || time.Since(begun) > 10*time.Second {
		t.Fatalf("answer-first click: %+v %v %v", res, conf != nil, err)
	}
	for _, r := range []lookup.Request{{Kind: lookup.KindRefs, Name: "Hello"}, {Kind: lookup.KindRefs, Pos: at, Name: "Hello"}} {
		res := lookOK(t, svc, r)
		if res.Layer != index.LayerIndex || res.Fallback != lookup.NoteRefsElsewhere || res.Notes[0] != lookup.NoteRefsElsewhere || len(res.Hits) != 1 || res.Hits[0].Line != 3 {
			t.Fatalf("refs %+v: %+v", r.Pos, res)
		}
	}
	if _, err := h.Rename(context.Background(), atCall(root), snapOf(t, atCall(root).Path), "Hi"); !errors.Is(err, lookup.ErrElsewhere) {
		t.Fatalf("rename: %v", err)
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d gopls started, want 1", n)
	}

	// the holder exits: the next question here takes the lock (R49a)
	if err := one.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	fk.set("def.json", defJSON(root, 2, 5))
	res = lookOK(t, svc, lookup.Request{Kind: lookup.KindDef, Pos: at, Name: "Hello"})
	if res.Layer != index.LayerLanguageServer || res.Fallback != "" || len(res.Hits) != 1 {
		t.Fatalf("after the holder left: %+v", res)
	}
	if n := len(fk.methods("start")); n != 2 {
		t.Fatalf("%d gopls started, want 2 (this front took over)", n)
	}
	waitStatus(t, h, StatusReady)
}

func TestZZElsewhereOneProcessTwoEditors(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	o := fk.options()
	o.LockDir = realTemp(t)
	fr := newHooked(t, o)
	fk.set("def.json", defJSON(root, 2, 5))
	for i := range 2 {
		h := fr.Handle(root, ModeGopls, nil)
		defer h.Release()
		res := lookOK(t, serviceOf(t, h, root), lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: "a.go", Line: 5, Col: 9}, Name: "Hello"})
		if res.Layer != index.LayerLanguageServer || res.Fallback != "" || len(res.Hits) != 1 {
			t.Fatalf("editor %d: %+v", i, res)
		}
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d gopls started, want 1", n)
	}
}
