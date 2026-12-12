package front

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// BIG (pre-existing on editor c808c3258; answers open question "yes"):
// When StopNow (Editor.StopLookups) stops gopls while a definition query is
// already in flight inside cl.Definition, stopRepo closes the client without
// starting a restart (StatusStopped), and lookup/front/query.go:131 calls
// fr.classify without checking a.h.gate(a.gen): a clean exit maps ErrClosed
// (query.go:481-482) to "gopls restarting", and a killed shutdown maps
// ErrExited (query.go:478-480) to "gopls crashed". Either way, the definition
// answer shows a false word about gopls even though gopls was explicitly
// stopped and neither crashed nor is restarting.
func TestZZWalkWordSmallNeonStopNowInFlightSaysStopped(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	defer h.Release()

	// Warm gopls so it is running and ready.
	svc := serviceOf(t, h, root)
	req := lookup.Request{
		Kind:   lookup.KindDef,
		Pos:    &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Name:   "Hello",
		Budget: 20 * time.Second,
	}
	if _, err := svc.Lookup(context.Background(), req); err != nil {
		t.Fatalf("warmup: %v", err)
	}

	// Hold the next textDocument/definition inside fake gopls so StopNow lands
	// while the walk-first lookup is in flight.
	fk.set("hold", "")
	t.Cleanup(func() { fk.unset("hold") })
	reqs := fk.watchRequests()

	type out struct {
		res *lookup.Result
		err error
	}
	ch := make(chan out, 1)
	go func() {
		// Dirty asked file forces walk-first (same as LookupWalkFirst / local / stdlib).
		q := req
		q.Dirty = map[string]int64{"a.go": 1}
		res, _, err := svc.(lookup.Fast).LookupFast(context.Background(), q)
		ch <- out{res, err}
	}()

	for {
		select {
		case m := <-reqs:
			if m == "textDocument/definition" {
				goto inflight
			}
		case <-time.After(15 * time.Second):
			t.Fatal("timed out waiting for in-flight textDocument/definition")
		}
	}
inflight:
	h.StopNow()

	var got out
	select {
	case got = <-ch:
	case <-time.After(15 * time.Second):
		t.Fatal("lookup hung after StopNow")
	}
	if got.err != nil {
		t.Fatalf("unexpected error: %v", got.err)
	}
	waitStatus(t, h, StatusStopped)
	if h.Gopls() != nil {
		t.Fatalf("expected gopls stopped, but h.Gopls() != nil")
	}
	if got.res.Fallback != "gopls stopped" {
		t.Fatalf("StopNow while lookup in flight falsely reported %q (notes=%q) even though gopls is %q (neither crashed nor restarting)",
			got.res.Fallback, got.res.Notes, h.Status())
	}
}

// BIG (pre-existing on editor c808c3258; answers open question "yes"):
// In a git repo containing a nested git repo with its own go.mod, clicking a Go
// symbol in a file inside the nested repo while gopls is not running fails in
// lookup/front/query.go:72 with lookup.ErrBadRequest before gopls is ever
// started. index/lookup/service.go:407-411 wraps that unhandled error as
// LayerLanguageServer ("gopls") with Fallback "gopls error: bad lookup request: ...",
// falsely claiming gopls ran and returned an error.
func TestZZWalkWordSmallNeonNestedRepoNotGoplsError(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())

	top := realTemp(t)
	writeFile := func(rel, body string) {
		t.Helper()
		p := filepath.Join(top, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("go.mod", "module example.com/top\n\ngo 1.22\n")
	writeFile("a.go", "package top\n\nfunc Top() {}\n")
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}

	nested := filepath.Join(top, "sub")
	writeFile("sub/go.mod", "module example.com/sub\n\ngo 1.22\n")
	writeFile("sub/x.go", "package sub\n\nfunc Helper() {}\n\nvar _ = Helper\n")
	if out, err := testgit.Command("", "init", "-q", nested).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}

	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	h := fr.Handle(ws.ID().Root, ModeGopls, nil)
	defer h.Release()

	svc := lookup.New(ws, h).(lookup.Fast)
	res, conf, err := svc.LookupFast(context.Background(), lookup.Request{
		Kind:   lookup.KindDef,
		Pos:    &lookup.Pos{Path: "sub/x.go", Line: 5, Col: 9},
		Name:   "Helper",
		Budget: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if conf != nil {
		t.Fatalf("unexpected confirm for nested repo")
	}
	if starts := len(fk.methods("start")); starts != 0 {
		t.Fatalf("expected gopls never started, got %d starts", starts)
	}
	if res.Layer == index.LayerLanguageServer || strings.HasPrefix(res.Fallback, "gopls error:") {
		t.Fatalf("nested repo refused before starting gopls, yet answer falsely blames gopls: layer=%q fallback=%q notes=%q",
			res.Layer, res.Fallback, res.Notes)
	}
}
