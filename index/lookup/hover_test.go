package lookup

// LookupHover on the last snapshot: the hovered file changed on disk
// before or during the call is silent, a hover never walks, and a
// non-Go file is ErrOff.

import (
	"context"
	"crypto/sha256"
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
	v2 := "package p\n\n// F, rewritten.\nfunc F() {}\n"
	during := false
	svc := New(ws, fnHoverer{fn: func() (string, error) {
		if during {
			write(v2)
		}
		return "func F()", nil
	}}).(Hovers)
	ask := func(path string, seen workspace.Blob, wantText, wantWhy string) {
		t.Helper()
		if text, why, err := svc.LookupHover(context.Background(), Request{Pos: &Pos{Path: path, Line: 3, Col: 6}, Seen: seen}); err != nil || text != wantText || why != wantWhy {
			t.Fatalf("%s: %q %q %v, want %q %q", path, text, why, err, wantText, wantWhy)
		}
	}
	snap := ws.Last()
	if snap == nil {
		var err error
		if snap, err = ws.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	h1 := snap.Files["a.go"]
	h2 := workspace.Blob(sha256.Sum256([]byte(v2)))
	walks := ws.Stats().Refreshes
	ask("a.go", h1, "func F()", "")
	ask("go.mod", h1, "", ErrOff.Error())
	during = true
	ask("a.go", h1, "", "changed since walked")
	during = false
	ask("a.go", h1, "", "not the text shown")   // tab not reloaded (held && !same): no walk
	ask("a.go", h2, "", "changed since walked") // tab reloaded, no HoverSender: no walk
	if n := ws.Stats().Refreshes - walks; n != 0 {
		t.Fatalf("hovers walked %d times", n)
	}
}
