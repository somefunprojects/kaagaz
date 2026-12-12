package lookup_test

// Reviewer rev-lookup-b: a position inside a .git (R48: bytes inside any
// .git, at any depth, are internals; only byte-equal ".git" components).

import (
	"context"
	"errors"
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

// An agent's `dt def .git/hooks/x.go:1:1` is handed to gopls as
// <root>/.git/hooks/x.go (gopls then reads bytes inside .git), and the
// answer says "answered by gopls" with no hits and no note, as if gopls
// had looked at a worktree file. A .git position is outside the worktree's
// files: refuse it (outside) or answer from the index without asking gopls.
func TestZZRevLookupBGitPositionNotSentToGopls(t *testing.T) {
	f := newFx(t, nil)
	f.ls.Any = &fakels.Reply{Answer: Answer{}}
	for _, p := range []string{".git/hooks/x.go", "sub/.git/x.go", f.root + "/.git/x.go"} {
		for _, k := range []Kind{KindDef, KindRefs} {
			res, err := f.svc.Lookup(context.Background(), Request{Kind: k, Pos: &Pos{Path: p, Line: 1, Col: 1}})
			if err != nil && !errors.Is(err, ErrOutside) && !errors.Is(err, ErrBadRequest) {
				t.Errorf("%v %s: %v", k, p, err)
			}
			if err == nil && res.Layer != "index" {
				t.Errorf("%v %s: answered by %q with %d hits and notes %q", k, p, res.Layer, len(res.Hits), res.Notes)
			}
		}
	}
	for _, c := range f.ls.Calls() { // b-cut (R49b): no Seq calls any more; any call is gopls asked
		t.Errorf("gopls was asked inside .git: %s %s", c.Method, c.At.Path)
	}
}
