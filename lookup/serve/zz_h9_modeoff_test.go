package serve

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// h9: with the mode off, no lookup answers: cmd-click (definition),
// references and implementations at a position, as the editor asks them
// (defFunc), and dt's by-name ones, each say lookups are off and land
// nothing; for an editor at the worktree top and one below it (rooted).
// off → index → gopls → off at runtime.
func TestH9ModeOffNothingAnswers(t *testing.T) {
	top := t.TempDir()
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	src := "package x\n\nfunc Two() int { return 2 }\n\nvar _ = Two()\n"
	for _, p := range []string{"a.go", "sub/b.go"} {
		os.MkdirAll(filepath.Join(top, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(top, p), []byte(src), 0o644)
	}
	os.WriteFile(filepath.Join(top, "go.mod"), []byte("module example.com/x\n\ngo 1.21\n"), 0o644)
	t.Setenv("PATH", t.TempDir()) // no gopls
	t.Setenv("GOPATH", t.TempDir())
	ctx := context.Background()
	for _, c := range []struct{ root, file string }{{top, "a.go"}, {filepath.Join(top, "sub"), "b.go"}} {
		l, _, h, err := lookups(c.root, "", nil, Options{Mode: front.ModeOff})
		if err != nil {
			t.Fatal(err)
		}
		ask := defFunc(l)
		off := func(when string) {
			t.Helper()
			for _, k := range []ui.LookKind{ui.LookDef, ui.LookRefs, ui.LookImpl} {
				res, err := ask(ctx, ui.DefRequest{Path: c.file, Line: 5, Col: 9, Name: "Two", Kind: k})
				if err != nil || res.Fallback != lookup.NoteLookupsOff || res.Layer != "" || hits(res) != 0 {
					t.Errorf("%s, %s, kind %d at a position: %+v %v", c.root, when, k, res, err)
				}
			}
			for name, f := range map[string]func() (wire.LookupResult, error){
				"refs":   func() (wire.LookupResult, error) { return l.Refs(ctx, wire.SymbolRequest{Name: "Two"}) },
				"def":    func() (wire.LookupResult, error) { return l.Def(ctx, wire.SymbolRequest{Name: "Two"}) },
				"search": func() (wire.LookupResult, error) { return l.Search(ctx, wire.SearchRequest{Pattern: "Two"}) },
			} {
				if res, err := f(); err != nil || res.Fallback != lookup.NoteLookupsOff || hits(res) != 0 {
					t.Errorf("%s, %s, dt %s: %+v %v", c.root, when, name, res, err)
				}
			}
		}
		off("off")
		h.SetMode(front.ModeIndex)
		res, err := ask(ctx, ui.DefRequest{Path: c.file, Line: 5, Col: 9, Name: "Two", Kind: ui.LookRefs})
		if err != nil || res.Layer != "" || res.Fallback != lookup.ErrIndexOnly.Error() || hits(res) != 0 { // gopls-wait: search only
			t.Errorf("%s, index: %+v %v", c.root, res, err)
		}
		h.SetMode(front.ModeGopls)
		res, err = ask(ctx, ui.DefRequest{Path: c.file, Line: 5, Col: 9, Name: "Two", Kind: ui.LookRefs})
		if err != nil || res.Layer != "" || res.Fallback != lookup.ErrOff.Error() || hits(res) != 0 {
			t.Errorf("%s, gopls with none installed: %+v %v", c.root, res, err)
		}
		h.SetMode(front.ModeOff)
		off("off again")
		h.Release()
	}
}

// hits counts what would land: every hit of every group.
func hits(r wire.LookupResult) int {
	n := 0
	for _, g := range r.Groups {
		n += len(g.Hits)
	}
	return n
}

// slowSvc is a Service whose answer waits for release; entered says it
// began.
type slowSvc struct {
	entered, release chan struct{}
}

func (s slowSvc) Lookup(ctx context.Context, r lookup.Request) (*lookup.Result, error) {
	close(s.entered)
	<-s.release
	return &lookup.Result{Kind: r.Kind, Layer: "index", Hits: []lookup.Hit{{}}}, nil
}

// A mode flip to off while a lookup is in flight: its answer does not land.
func TestH9OffWhileInFlight(t *testing.T) {
	top := t.TempDir()
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	_, _, h, err := lookups(top, "", nil, Options{Mode: front.ModeIndex})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	s := slowSvc{make(chan struct{}), make(chan struct{})}
	g := offGate{s, h}
	done := make(chan *lookup.Result, 1)
	go func() {
		res, _ := g.Lookup(context.Background(), lookup.Request{Kind: lookup.KindRefs, Name: "Two"})
		done <- res
	}()
	<-s.entered
	h.SetMode(front.ModeOff)
	close(s.release)
	if res := <-done; res.Fallback != lookup.NoteLookupsOff || len(res.Hits) != 0 {
		t.Fatalf("an answer landed after off: %+v", res)
	}
}

// Two editors of one repository in one process, one off and one index
// only: each keeps its own mode.
func TestH9TwoEditorsTwoModes(t *testing.T) {
	top := t.TempDir()
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	os.WriteFile(filepath.Join(top, "go.mod"), []byte("module example.com/x\n\ngo 1.21\n"), 0o644)
	os.WriteFile(filepath.Join(top, "a.go"), []byte("package x\n\nfunc Two() int { return 2 }\n\nvar _ = Two()\n"), 0o644)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GOPATH", t.TempDir())
	ctx := context.Background()
	lOff, _, hOff, err := lookups(top, "", nil, Options{Mode: front.ModeOff})
	if err != nil {
		t.Fatal(err)
	}
	defer hOff.Release()
	lIdx, _, hIdx, err := lookups(top, "", nil, Options{Mode: front.ModeIndex})
	if err != nil {
		t.Fatal(err)
	}
	defer hIdx.Release()
	req := ui.DefRequest{Path: "a.go", Line: 5, Col: 9, Name: "Two", Kind: ui.LookRefs}
	for range 3 {
		if res, _ := defFunc(lOff)(ctx, req); res.Fallback != lookup.NoteLookupsOff || hits(res) != 0 {
			t.Fatalf("the off editor answered: %+v", res)
		}
		if res, _ := defFunc(lIdx)(ctx, req); res.Fallback != lookup.ErrIndexOnly.Error() || hits(res) != 0 {
			t.Fatalf("the index editor: %+v", res)
		}
		hOff.SetMode(front.ModeOff)
		hIdx.SetMode(front.ModeIndex)
	}
}

// The feed by mode: off reads no buffer; index only reads them for Dirty
// (the index's unsaved labels) and sends nothing; a mode change (its
// count) resends everything in gopls mode, since the front dropped it.
func TestH9FeedByMode(t *testing.T) {
	ov := &fakeOv{}
	mode, gen := front.ModeOff, uint64(0)
	reads := 0
	f := &feed{bufs: func() []ui.Unsaved {
		reads++
		return []ui.Unsaved{{Path: "a.go", Text: snap("package x // edited\n")}}
	}, ov: ov, mode: func() (front.Mode, uint64) { return mode, gen }, root: "/w"}
	if d, _, _ := f.update(); reads != 0 || len(d) != 0 || len(ov.calls) != 0 {
		t.Fatalf("off: %d reads, dirty %v, calls %v", reads, d, ov.calls)
	}
	mode, gen = front.ModeIndex, 1
	if d, _, _ := f.update(); reads != 1 || len(d) != 1 || len(ov.calls) != 0 {
		t.Fatalf("index: %d reads, dirty %v, calls %v", reads, d, ov.calls)
	}
	mode, gen = front.ModeGopls, 2
	f.update()
	f.update() // nothing changed: nothing sent again
	if len(ov.calls) != 1 {
		t.Fatalf("gopls: calls %v, want one open", ov.calls)
	}
	gen = 4 // off and back between two questions: the front dropped it
	f.update()
	if len(ov.calls) != 2 {
		t.Fatalf("after a mode round trip: calls %v, want it opened again", ov.calls)
	}
}
