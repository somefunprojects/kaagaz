package lookup_test

// Reviewer rev-lookup-b: hostile positions from agents (note 17 §11: pos
// is "root-relative or absolute inside the root; 1-based; col in bytes").

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// A huge column (any agent can send col 9223372036854775807 over the wire,
// and `dt refs a.go:2:9223372036854775807` parses it) must be a request
// error or "no identifier", never a panic: start+col-1 in index.Offset
// overflows to a negative offset and IdentAt slices src[negative:].
func TestZZRevLookupBHugeColumnNoPanic(t *testing.T) {
	f := newFx(t, nil)
	for _, k := range []Kind{KindRefs, KindDef} {
		for _, p := range []Pos{
			{Path: "a.go", Line: 3, Col: math.MaxInt},
			{Path: "a.go", Line: 3, Col: math.MaxInt - 1},
			{Path: "a.go", Line: math.MaxInt, Col: math.MaxInt},
		} {
			var res *Result
			err := safego.Call("lookup", func() error {
				var err error
				res, err = f.svc.Lookup(context.Background(), Request{Kind: k, Pos: &p})
				return err
			})
			var pe *safego.Error
			if errors.As(err, &pe) {
				t.Fatalf("%v at %+v panicked: %v", k, p, pe.Val)
			}
			if err != nil && !errors.Is(err, ErrBadRequest) {
				t.Fatalf("%v at %+v: %v", k, p, err)
			}
			if err == nil && len(res.Hits) != 0 {
				t.Fatalf("%v at %+v: hits past the end of the line: %+v", k, p, res.Hits)
			}
		}
	}
}

// The same panic through gopls's answer: finish computes the asked name
// with IdentAt at the request position before it looks at the locations.
func TestZZRevLookupBHugeColumnGoplsAnswerNoPanic(t *testing.T) {
	dir := t.TempDir()
	fixture.MainRepo(t, dir)
	fixture.Write(t, dir, tree)
	fixture.Age(t, dir)
	ls := &fakels.LS{}
	ls.Any = &fakels.Reply{Answer: Answer{Build: "test"}}
	f := openFx(t, dir, ls)
	p := Pos{Path: "a.go", Line: 3, Col: math.MaxInt}
	err := safego.Call("lookup", func() error {
		_, err := f.svc.Lookup(context.Background(), Request{Kind: KindRefs, Pos: &p})
		return err
	})
	var pe *safego.Error
	if errors.As(err, &pe) {
		t.Fatalf("panicked: %v", pe.Val)
	}
}

// An absolute path spelled through a symlink to the worktree (macOS
// /var → /private/var, /tmp → /private/tmp, or any symlinked checkout) is
// inside the root. `dt` joins a relative FILE to its cwd, and os.Getwd
// returns $PWD's spelling, so an agent whose shell sits in /tmp/wt gets
// "outside" for `dt refs a.go:3:6`; `dt open a.go` (ui.Control.resolve)
// resolves symlinks and works from the same shell.
func TestZZRevLookupBSymlinkedRootSpellingIsInside(t *testing.T) {
	f := newFx(t, nil)
	link := filepath.Join(t.TempDir(), "wt-link")
	if err := os.Symlink(f.root, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(link, "a.go"),
		filepath.Join(link, "sub", "..", "a.go"),
	} {
		_, err := f.svc.Lookup(context.Background(), Request{Kind: KindRefs, Pos: &Pos{Path: p, Line: 3, Col: 6}})
		if err != nil {
			t.Errorf("%s (a symlink to the root): %v", p, err)
		}
	}
}
