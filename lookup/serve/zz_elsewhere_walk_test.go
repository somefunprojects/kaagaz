package serve

// A second process on the repo (R49a, ErrElsewhere) in the editor: the
// definition click lands on the index's definition by name, walk-first and
// answer-first, also in an editor rooted below the worktree top.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// elsewhereGopls is the front of a second process: gopls not running here,
// the as-is check finds the lock held (front heldElsewhere), every question
// ErrElsewhere.
type elsewhereGopls struct{}

func (elsewhereGopls) Definition(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrElsewhere
}

func (elsewhereGopls) DefinitionAsIs(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrElsewhere
}

func (elsewhereGopls) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrElsewhere
}

// Walk-first (LookupWalkFirst: defFunc only): the click lands on Helper's
// definition, by name, the strip saying why; find references lists the
// definition, the strip saying these are not references.
func TestZZElsewhereWalkFirstClickLands(t *testing.T) {
	c := calibWindow(t, "", "a.go", map[string]string{"go.mod": "module p\n", "a.go": refsSrc})
	c.withLookups(elsewhereGopls{})
	msg := c.define(strings.Index(refsSrc, "\tHelper") + 2)
	if msg != "definition of Helper: a.go:3 · "+lookup.ErrElsewhere.Error()+" (+1 notes)" || c.l.W.Summary().File != "a.go" {
		t.Fatalf("strip %q in %s", msg, c.l.W.Summary().File)
	}
	// the headline says these are definitions, references needing gopls
	const why = ", by name, not by type · definitions from Go files only (go/parser), matched by name"
	if msg := c.refs(strings.Index(refsSrc, "\tHelper") + 2); msg != "definition of Helper: a.go:3 (refs need gopls)"+why {
		t.Fatalf("refs %q", msg)
	}
	if msg := c.refs(strings.Index(refsSrc, "func Helper") + 6); msg != "no other definitions of Helper (refs need gopls)"+why { // asked on the definition itself
		t.Fatalf("refs on the definition %q", msg)
	}
	const local = "package p\n\nfunc f() int {\n\tn := 1\n\treturn n\n}\n"
	c = calibWindow(t, "", "a.go", map[string]string{"go.mod": "module p\n", "a.go": local})
	c.withLookups(elsewhereGopls{})
	if msg := c.refs(strings.Index(local, "return n") + 7); msg != "no definition of n (refs need gopls in the other window) · definitions from Go files only (go/parser), matched by name" { // a local: the index has none
		t.Fatalf("refs with no definition %q", msg)
	}
}

// Answer-first: gopls is not running here, so the click walks at once and
// lands, with no confirm pending.
func TestZZElsewhereAnswerFirstClickLands(t *testing.T) {
	r := revmapWindow(t, "a.go", map[string]string{"a.go": afUse, "b.go": afDef})
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: &fakeOv{}, root: r.top}
	lk := lookupwire.New(lookup.New(ws, elsewhereGopls{}), f.sync).(lookupwire.Fast)
	r.l.W.SetDefFast(defFastFunc(lk, context.Background()))
	for range 2 { // the first has no last walk; the second does
		if msg := r.def(); msg != "definition of Helper: b.go:3 · "+lookup.ErrElsewhere.Error()+" (+2 notes)" { // the last: walked: gopls elsewhere
			t.Fatalf("strip %q", msg)
		}
		r.onDef()
	}
	v, conf, err := lk.AtFast(context.Background(), "a.go", 3, 14, "Helper")
	if err != nil || conf != nil || hitsOf(v) != "b.go:3" || v.Notes[len(v.Notes)-1] != lookup.NoteWalkedElsewhere {
		t.Fatalf("%+v %v %v", v, conf != nil, err)
	}
}

// Rooted below the top: the index's hits are named from the editor's root.
func TestZZElsewhereRooted(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{"sub/a.go": afUse, "sub/b.go": afDef} {
		p := filepath.Join(top, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	r := rooted{Lookups: lookupwire.New(lookup.New(ws, elsewhereGopls{}), nil), top: top, sub: "sub/"}
	for name, ask := range map[string]func() (wire.LookupResult, error){
		"click": func() (wire.LookupResult, error) {
			v, _, err := r.AtFast(context.Background(), "a.go", 3, 14, "Helper")
			return v, err
		},
		"kgz def": func() (wire.LookupResult, error) {
			return r.Def(context.Background(), wire.SymbolRequest{Name: "Helper"})
		},
	} {
		v, err := ask()
		if err != nil || hitsOf(v) != "b.go:3" || v.Layer != wire.LayerIndex || v.Fallback != lookup.ErrElsewhere.Error() {
			t.Fatalf("%s: %+v %v", name, v, err)
		}
	}
}
