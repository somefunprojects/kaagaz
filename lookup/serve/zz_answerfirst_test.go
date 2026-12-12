package serve

// Answer first, confirm after (P1), through the real service, front and
// gopls: when the definition is answered from the last walk, and when it
// walks first exactly as before; and the confirm's refusals.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

type fastRepo struct {
	t    *testing.T
	root string
	h    *front.Handle
	fr   *front.Front
	ws   *workspace.Workspace
	l    lookupwire.Lookups
	f    lookupwire.Fast
}

// newFastRepo is a git worktree of files with a real gopls behind a handle,
// wired as lookupsAll wires it. Skips without ~/go/bin/gopls.
func newFastRepo(t *testing.T, files map[string]string) *fastRepo {
	t.Helper()
	home, _ := os.UserHomeDir()
	bin := filepath.Join(home, "go", "bin", "gopls")
	if _, err := os.Stat(bin); err != nil {
		t.Skip("gopls not installed at ~/go/bin/gopls")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &fastRepo{t: t, root: root}
	for n, s := range files {
		r.put(n, s)
	}
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		fr.Shutdown(c)
	})
	r.h, r.fr, r.ws = fr.Handle(root, front.ModeGopls, nil), fr, ws
	r.l = lookupwire.NewFedTracked(offGate{lookup.New(ws, r.h), r.h}, &lookupwire.FedTracker{}, nil)
	r.f = r.l.(lookupwire.Fast)
	return r
}

func (r *fastRepo) put(name, s string) {
	r.t.Helper()
	p := filepath.Join(r.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *fastRepo) fast(path string, line, col int, name string) (wire.LookupResult, lookupwire.Confirm) {
	r.t.Helper()
	v, c, err := r.f.AtFast(context.Background(), path, line, col, name)
	if err != nil {
		r.t.Fatal(err)
	}
	return v, c
}

// warm asks until gopls answers fast and its confirm says the same: after
// an answer by name while gopls loads, the walk-first question starts gopls
// (as lookup/serve's warm does).
func (r *fastRepo) warm(path string, line, col int, name, want string) {
	r.t.Helper()
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		v, c := r.fast(path, line, col, name)
		if strings.HasPrefix(v.Fallback, lookup.ByName) {
			r.today(path, line, col, name)
		} else if hitsOf(v) == want && c != nil {
			_, same, err := c(context.Background())
			if err != nil || !same {
				r.t.Fatalf("a quiet confirm: same %v, %v", same, err)
			}
			return
		}
		if time.Now().After(end) {
			r.t.Fatalf("never warm: %q %+v (confirm %v)", hitsOf(v), v.Notes, c != nil)
		}
	}
}

// today is the walk-first answer to the same question, Checked aside.
func (r *fastRepo) today(path string, line, col int, name string) wire.LookupResult {
	r.t.Helper()
	v, err := r.l.DefAt(context.Background(), path, line, col, name)
	if err != nil {
		r.t.Fatal(err)
	}
	v.Checked = time.Time{}
	return v
}

func sameAnswer(a, b wire.LookupResult) bool {
	a.Checked, b.Checked = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

const afMod = "module example.com/p\n\ngo 1.21\n"

// Acceptance 1: the clean-tab hole. a.go, unchanged in the editor, is
// written on disk after the last walk: gopls still holds Last's a.go, where
// the asked column names another identifier. The answer walks first, and
// is right.
func TestAnswerFirstCleanTabHole(t *testing.T) {
	r := newFastRepo(t, map[string]string{"go.mod": afMod,
		"a.go": "package p\n\nvar _ = Alpha\n",
		"b.go": "package p\n\nvar Alpha = 1\n\nvar Beta = 2\n"})
	r.warm("a.go", 3, 9, "Alpha", "b.go:3")
	r.put("a.go", "package p\n\nvar _ = Beta\n")
	v, c := r.fast("a.go", 3, 9, "Beta")
	if c != nil || hitsOf(v) != "b.go:5" {
		t.Fatalf("asked file changed on disk: confirm %v, hits %q (want walk-first, b.go:5)", c != nil, hitsOf(v))
	}
}

// Acceptance 2: noisy. c.go, which the answer depends on (the type of x),
// changes after the last walk: the fast answer is T1's Helper, the confirm
// finds T2's (marked Stale by the window: zz_answerfirst_ui_test.go).
func TestAnswerFirstNoisyConfirmFindsAnother(t *testing.T) {
	r := newFastRepo(t, map[string]string{"go.mod": afMod,
		"a.go": "package p\n\nvar x = mk()\n\nvar _ = x.Helper\n",
		"b.go": "package p\n\ntype T1 struct{}\n\nfunc (T1) Helper() {}\n\ntype T2 struct{}\n\nfunc (T2) Helper() {}\n",
		"c.go": "package p\n\nfunc mk() T1 { return T1{} }\n"})
	r.warm("a.go", 5, 11, "Helper", "b.go:5")
	r.put("c.go", "package p\n\nfunc mk() T2 { return T2{} }\n")
	v, c := r.fast("a.go", 5, 11, "Helper")
	if c == nil || hitsOf(v) != "b.go:5" {
		t.Fatalf("fast answer: confirm %v, hits %q (want Last's b.go:5)", c != nil, hitsOf(v))
	}
	v2, same, err := c(context.Background())
	if err != nil || same || hitsOf(v2) != "b.go:9" {
		t.Fatalf("confirm: same %v, hits %q, %v (want not same, b.go:9)", same, hitsOf(v2), err)
	}
}

// Acceptance 3: the fallbacks give exactly today's answer, no confirm.
func TestAnswerFirstFallbacksAreToday(t *testing.T) {
	r := newFastRepo(t, map[string]string{"go.mod": afMod,
		"a.go": "package p\n\n// Alpha in a comment\nvar _ = Alpha\n",
		"b.go": "package p\n\nvar Alpha = 1\n"})
	r.warm("a.go", 4, 9, "Alpha", "b.go:3")
	check := func(what, path string, line, col int, name string) {
		t.Helper()
		v, c := r.fast(path, line, col, name)
		if c != nil {
			t.Fatalf("%s: a confirm (fast path taken): %q", what, hitsOf(v))
		}
		want := r.today(path, line, col, name)
		v.Notes = dropWhy(t, v.Notes, want.Notes) // the words aside (zz_walkwhy_test.go)
		if !sameAnswer(v, want) {
			t.Fatalf("%s: not today's answer\n got  %+v\n want %+v", what, v, want)
		}
	}
	check("0 hits (a comment)", "a.go", 3, 4, "Alpha")
	check("outside the root", filepath.Join(t.TempDir(), "x.go"), 1, 1, "X")
	// FedMoved: b.go saved after the last walk, then cmd-B into it
	r.put("b.go", "package p\n\n\nvar Alpha = 1\n")
	v, c := r.fast("a.go", 4, 9, "Alpha")
	if c != nil || hitsOf(v) != "b.go:4" {
		t.Fatalf("FedMoved: confirm %v, hits %q (want walk-first b.go:4)", c != nil, hitsOf(v))
	}
}

// Acceptance 3, the cases real gopls does not give at will: several hits,
// and Changed (a .git appears over the hit's folder while gopls answers).
func TestAnswerFirstFallbacksSeveralAndChanged(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(n, s string) {
		p := filepath.Join(top, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("a.go", "package p\n\nvar _ = Two\n")
	put("b.go", "package p\n\nvar Two = 1\n")
	put("sub/c.go", "package p\n\nvar Two = 2\n")
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	g := &afGopls{root: top}
	svc := lookup.New(ws, g).(lookup.Fast)
	req := lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: "a.go", Line: 3, Col: 9}, Name: "Two", Budget: time.Minute}
	if _, err := ws.Refresh(context.Background()); err != nil { // a Last
		t.Fatal(err)
	}
	for _, c := range []struct {
		what string
		locs []string
		git  bool
	}{{"several hits", []string{"b.go", "sub/c.go"}, false}, {"Changed", []string{"sub/c.go"}, true}} {
		g.locs, g.git = c.locs, c.git
		res, conf, err := svc.LookupFast(context.Background(), req)
		if err != nil || conf != nil {
			t.Fatalf("%s: confirm %v, %v", c.what, conf != nil, err)
		}
		g.git = false
		want, err := svc.Lookup(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		res.Checked, want.Checked = time.Time{}, time.Time{}
		res.Notes = dropWhy(t, res.Notes, want.Notes)
		if !reflect.DeepEqual(res, want) {
			t.Fatalf("%s: not today's answer\n got  %+v\n want %+v", c.what, res, want)
		}
		os.RemoveAll(filepath.Join(top, "sub", ".git"))
	}
}

// afGopls answers locs (line 3, column 5 of each); git: a .git appears in
// sub/ first (the boundary moves under the answer).
type afGopls struct {
	root string
	locs []string
	git  bool
}

func (g *afGopls) Definition(_ context.Context, _ lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	if g.git {
		os.MkdirAll(filepath.Join(g.root, "sub", ".git"), 0o755)
	}
	var a lookup.Answer
	for _, p := range g.locs {
		a.Locs = append(a.Locs, lookup.Loc{Path: filepath.Join(g.root, filepath.FromSlash(p)), Line: 3, Col: 5})
	}
	return a, nil
}

func (g *afGopls) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}

// Acceptance 4: between the legs, a mode bounce (gopls, index, gopls), a
// gopls restart, or lookups turned off: none is confirmed.
func TestAnswerFirstConfirmRefusedAcrossModesAndRestarts(t *testing.T) {
	r := newFastRepo(t, map[string]string{"go.mod": afMod,
		"a.go": "package p\n\nvar _ = Alpha\n",
		"b.go": "package p\n\nvar Alpha = 1\n"})
	// another editor on the worktree keeps its gopls (and the folder) up
	// when this one leaves gopls mode: only the mode's checks see it
	other := lookup.New(r.ws, r.fr.Handle(r.root, front.ModeGopls, nil))
	if res, err := other.Lookup(context.Background(), lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: "a.go", Line: 3, Col: 9}, Budget: time.Minute}); err != nil || len(res.Hits) != 1 {
		t.Fatalf("the other editor's question: %+v %v", res, err)
	}
	for _, c := range []struct {
		what    string
		between func()
	}{
		{"mode bounce", func() { r.h.SetMode(front.ModeIndex); r.h.SetMode(front.ModeGopls) }},
		{"gopls restart", func() { r.h.StopNow() }},
		{"lookups off", func() { r.h.SetMode(front.ModeOff) }},
	} {
		r.h.SetMode(front.ModeGopls)
		r.warm("a.go", 3, 9, "Alpha", "b.go:3")
		v, conf := r.fast("a.go", 3, 9, "Alpha")
		if conf == nil {
			t.Fatalf("%s: no fast answer: %q", c.what, hitsOf(v))
		}
		c.between()
		if _, same, err := conf(context.Background()); same || err == nil {
			t.Fatalf("%s: confirmed (same %v, err %v)", c.what, same, err)
		}
	}
}

// Acceptance 5 (service side): a confirm's walk ends when the lookups stop
// (serve.Late's stop), and its wait for a walk ends with its context.
func TestAnswerFirstConfirmEndsWithStop(t *testing.T) {
	blocked := make(chan struct{})
	f := afBlocking{blocked}
	life, stop := context.WithCancel(context.Background())
	fn := defFastFunc(f, life)
	_, conf, err := fn(context.Background(), uiDefReq())
	if err != nil || conf == nil {
		t.Fatal(conf == nil, err)
	}
	done := make(chan error, 1)
	go func() { _, _, err := conf(context.Background()); done <- err }()
	<-blocked
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("confirm after stop: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the confirm outlived stop")
	}
}

type afBlocking struct{ blocked chan struct{} }

func (b afBlocking) AtFast(context.Context, string, int, int, string) (wire.LookupResult, lookupwire.Confirm, error) {
	return wire.LookupResult{}, func(ctx context.Context) (wire.LookupResult, bool, error) {
		close(b.blocked)
		<-ctx.Done()
		return wire.LookupResult{}, false, ctx.Err()
	}, nil
}

func uiDefReq() ui.DefRequest {
	return ui.DefRequest{Path: "a.go", Line: 1, Col: 1, Name: "X", Kind: ui.LookDef}
}
