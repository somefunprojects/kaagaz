package front

// Review round 2 (other-unsaved):
// queryNow (and renameNow) samples f.others(h, cl, others) only at two points:
// immediately before call(cl, ctx, pos) and immediately after it. When another
// editor opens an unsaved overlay and closes (or releases) it while the call is
// in flight in gopls, both samples see no other-owned overlay, so ans.Others is
// empty. Through index/lookup.Service, a location gopls counted in that
// transient overlay (say A.Do on line 4 of A's unsaved x.go, where disk x.go
// has B.Do on line 4 at the same column) passes finish's disk and wholeIdent
// checks completely unmarked (Stale: false, Fed: 0), giving the asker an
// unmarked jump to the wrong declaration.
//
// This is outside both admitted cases: the asker did not feed anything before
// another editor's close, and both Open and Close finished cleanly while the
// request was in flight, well before the call returned.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

const (
	r2UseSrc  = "package p\n\nvar _ = A{}.Do\n" // Do at 3:13
	r2DiskX   = "package p\n\ntype A struct{}\ntype B struct{}\n\nfunc (A) Do() {}\nfunc (B) Do() {}\n"
	r2UnsaveX = "package p\n\ntype A struct{}\ntype B struct{}\n\nfunc (B) Do() {}\nfunc (A) Do() {}\n"
)

func r2LocJSON(t *testing.T, abs string, line0, char0, length int) string {
	t.Helper()
	uri, err := goplsclient.PathToURI(abs)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal([]any{map[string]any{
		"uri": uri,
		"range": map[string]any{
			"start": map[string]int{"line": line0, "character": char0},
			"end":   map[string]int{"line": line0, "character": char0 + length},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func waitMethod(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case got := <-ch:
			if got == want {
				return
			}
		case <-deadline:
			t.Fatalf("did not observe %q within 10s", want)
		}
	}
}

func r2SetupRepo(t *testing.T) (root, aPath, xPath string) {
	t.Helper()
	root = realTemp(t)
	write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
	aPath = filepath.Join(root, "a.go")
	xPath = filepath.Join(root, "x.go")
	write(t, aPath, r2UseSrc)
	write(t, xPath, r2DiskX)
	return root, aPath, xPath
}

// TestZZOthUnsavedR2InFlightOpenCloseUnmarkedJump forces an overlay to be
// opened and closed by editor A while editor C's lookup is held in gopls.
// Both f.others samples miss x.go, so lookup.Service returns x.go:7 (B.Do on
// disk, where A's unsaved x.go had A.Do) completely fresh (Stale=false, Fed=0).
func TestZZOthUnsavedR2InFlightOpenCloseUnmarkedJump(t *testing.T) {
	fk := newFake(t)
	reqCh := fk.watchRequests()
	fr := newHooked(t, fk.options())
	root, aPath, xPath := r2SetupRepo(t)

	hA := fr.Handle(root, ModeGopls, nil)
	defer hA.Release()
	hC := fr.Handle(root, ModeGopls, nil)
	defer hC.Release()

	// Warm gopls and load the folder with C.
	fk.set("def.json", r2LocJSON(t, xPath, 5, 9, 2)) // line 6 (0-based 5): A.Do on disk
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	svc := lookup.New(ws, hC)
	if _, err := svc.Lookup(context.Background(), lookup.Request{
		Kind: lookup.KindDef,
		Pos:  &lookup.Pos{Path: "a.go", Line: 3, Col: 13},
		Name: "Do",
	}); err != nil {
		t.Fatal(err)
	}
	waitMethod(t, reqCh, "textDocument/definition")

	// Script gopls to return x.go line 7 (0-based 6, col 9): A.Do in A's unsaved text,
	// which on disk is func (B) Do() {} at the exact same column.
	fk.set("def.json", r2LocJSON(t, xPath, 6, 9, 2))
	fk.set("hold", "1")

	type resPair struct {
		res *lookup.Result
		err error
	}
	done := make(chan resPair, 1)
	go func() {
		res, err := svc.Lookup(context.Background(), lookup.Request{
			Kind: lookup.KindDef,
			Pos:  &lookup.Pos{Path: "a.go", Line: 3, Col: 13},
			Name: "Do",
		})
		done <- resPair{res, err}
	}()

	// Wait until C's definition request has passed the pre-call f.others check
	// and is blocked inside gopls.
	waitMethod(t, reqCh, "textDocument/definition")

	// While C's call is in flight: A opens x.go (its unsaved text) and then
	// closes x.go before C's reply arrives. Both Open and Close finish cleanly.
	if err := hA.Open(xPath, 1, r2UnsaveX); err != nil {
		t.Fatalf("hA.Open: %v", err)
	}
	if err := hA.Close(xPath); err != nil {
		t.Fatalf("hA.Close: %v", err)
	}

	fk.unset("hold")
	got := <-done
	if got.err != nil {
		t.Fatalf("C Lookup: %v", got.err)
	}
	if len(got.res.Hits) != 1 {
		t.Fatalf("C Lookup hits = %+v, want 1 hit", got.res.Hits)
	}
	h := got.res.Hits[0]
	if !h.Stale || h.Fed != lookup.FedMoved {
		t.Errorf("C got unmarked hit %s:%d:%d (Stale=%v, Fed=%d) counted in A's transient overlay; want Stale=true, Fed=%d (FedMoved)",
			h.Path, h.Line, h.Col, h.Stale, h.Fed, lookup.FedMoved)
	}
	_ = aPath
}

// TestZZOthUnsavedR2InFlightOpenCloseKinds checks Definition, References, and
// Implementations directly at front.Handle when another editor opens and closes
// an overlay while the gopls call is in flight: ans.Others must include x.go.
func TestZZOthUnsavedR2InFlightOpenCloseKinds(t *testing.T) {
	cases := []struct {
		name   string
		file   string
		method string
		ask    func(h *Handle, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error)
	}{
		{"definition", "def.json", "textDocument/definition", func(h *Handle, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
			return h.Definition(context.Background(), at, snap)
		}},
		{"references", "refs.json", "textDocument/references", func(h *Handle, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
			return h.References(context.Background(), at, snap)
		}},
		{"implementations", "impl.json", "textDocument/implementation", func(h *Handle, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
			return h.Implementations(context.Background(), at, snap)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fk := newFake(t)
			reqCh := fk.watchRequests()
			fr := newHooked(t, fk.options())
			root, aPath, xPath := r2SetupRepo(t)

			hA := fr.Handle(root, ModeGopls, nil)
			defer hA.Release()
			hC := fr.Handle(root, ModeGopls, nil)
			defer hC.Release()

			at := lookup.Loc{Path: aPath, Line: 3, Col: 13}
			snap := snapOf(t, aPath)

			fk.set(tc.file, r2LocJSON(t, xPath, 5, 9, 2))
			if _, err := tc.ask(hC, at, snap); err != nil {
				t.Fatal(err)
			}
			waitMethod(t, reqCh, tc.method)

			fk.set(tc.file, r2LocJSON(t, xPath, 6, 9, 2))
			fk.set("hold", "1")
			type ansPair struct {
				ans lookup.Answer
				err error
			}
			done := make(chan ansPair, 1)
			go func() {
				ans, err := tc.ask(hC, at, snap)
				done <- ansPair{ans, err}
			}()
			waitMethod(t, reqCh, tc.method)

			if err := hA.Open(xPath, 1, r2UnsaveX); err != nil {
				t.Fatalf("hA.Open: %v", err)
			}
			if err := hA.Close(xPath); err != nil {
				t.Fatalf("hA.Close: %v", err)
			}

			fk.unset("hold")
			got := <-done
			if got.err != nil {
				t.Fatalf("%s: %v", tc.name, got.err)
			}
			if !slices.Contains(got.ans.Others, xPath) {
				t.Errorf("%s: ans.Others = %v, want %q recorded when another editor opened and closed it in flight", tc.name, got.ans.Others, xPath)
			}
		})
	}
}
