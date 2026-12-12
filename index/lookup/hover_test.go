package lookup

// LookupHover on the last snapshot: the hovered file changed on disk
// before or during the call is silent, a hover never walks, and a
// non-Go file is ErrOff.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

type fnHoverer struct {
	errHoverer
	fn func() (string, error)
}

func (h fnHoverer) Hover(context.Context, Loc, *workspace.Snapshot) (string, error) { return h.fn() }

func TestHoverLastSnapshot(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	during := false
	svc := New(ws, fnHoverer{fn: func() (string, error) {
		if during {
			write("package p\n\n// F, rewritten.\nfunc F() {}\n")
		}
		return "func F()", nil
	}}).(Hovers)
	ask := func(path, wantText, wantWhy string) {
		t.Helper()
		if text, why, err := svc.LookupHover(context.Background(), Request{Pos: &Pos{Path: path, Line: 3, Col: 6}}); err != nil || text != wantText || why != wantWhy {
			t.Fatalf("%s: %q %q %v, want %q %q", path, text, why, err, wantText, wantWhy)
		}
	}
	if ws.Last() == nil {
		if _, err := ws.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	walks := ws.Stats().Refreshes
	ask("a.go", "func F()", "")
	ask("go.mod", "", ErrOff.Error())
	during = true
	ask("a.go", "", "changed since walked")
	during = false
	ask("a.go", "", "changed since walked") // still: no hover walks
	if n := ws.Stats().Refreshes - walks; n != 0 {
		t.Fatalf("hovers walked %d times", n)
	}
}
