package front

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

func realGopls(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("real gopls: not in -short")
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "go", "bin", "gopls")
	if _, err := os.Stat(p); err != nil {
		t.Skip("gopls not installed at ~/go/bin/gopls")
	}
	return p
}

const (
	srcLib = "package lib\n\n// Warm doc.\nfunc WarmA() int { return 1 }\n"
	srcUse = "package lib\n\nvar Y = WarmA() + WarmA()\n"
)

// TestRealGopls: stock gopls through the front. There is no warm-up: the
// first query is sent right after the folder is added and gopls answers it
// only after its load (MetadataForFile and ReverseDependencies await the
// initial load in v0.24.0), so the first answers must be whole.
func TestRealGopls(t *testing.T) {
	bin := realGopls(t)
	main := realTemp(t)
	write(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(main, "go.mod"), "module example.com/lib\n\ngo 1.21\n")
	write(t, filepath.Join(main, "lib.go"), srcLib)
	write(t, filepath.Join(main, "use.go"), srcUse)
	wt := linkedWorktree(t, main)
	write(t, filepath.Join(wt, "go.mod"), "module example.com/lib\n\ngo 1.21\n")
	if err := os.Remove(filepath.Join(wt, "a.go")); err != nil { // package a: would clash with lib
		t.Fatal(err)
	}
	write(t, filepath.Join(wt, "b.go"), "package lib\n\nfunc WarmB() {}\n")

	h := newHooked(t, Options{Binary: bin})
	ctx := context.Background()
	at := lookup.Loc{Path: filepath.Join(main, "use.go"), Line: 3, Col: 9} // WarmA in "var Y = WarmA()"
	refsAt := func(at lookup.Loc) lookup.Answer {
		t.Helper()
		ans, err := h.References(ctx, at, snapOf(t, at.Path))
		if err != nil {
			t.Fatal(err)
		}
		return ans
	}

	refs := refsAt(at) // the first query: starts gopls, adds the folder
	lines := map[string][]int{}
	for _, l := range refs.Locs {
		lines[filepath.Base(l.Path)] = append(lines[filepath.Base(l.Path)], l.Line)
		if l.Unconverted {
			t.Errorf("unconverted %+v", l)
		}
	}
	if !slices.Equal(lines["lib.go"], []int{4}) || !slices.Equal(lines["use.go"], []int{3, 3}) || refs.Build == "" {
		t.Fatalf("References = %+v", refs)
	}
	def := h.answer(t, at)
	wantDef := lookup.Loc{Path: filepath.Join(main, "lib.go"), Line: 4, Col: 6}
	if len(def.Locs) != 1 || def.Locs[0] != wantDef {
		t.Fatalf("Definition = %+v, want %+v", def, wantDef)
	}

	// An edit on disk reaches gopls through the next query's snapshot.
	write(t, filepath.Join(main, "use.go"), "package lib\n\n\nvar Y = WarmA()\n")
	if refs2 := refsAt(lookup.Loc{Path: at.Path, Line: 4, Col: 9}); len(refs2.Locs) != 2 {
		t.Fatalf("after the edit: References = %+v", refs2)
	}

	// A comment is no identifier (References; gopls answers Definition
	// there with no locations, not an error).
	in := lookup.Loc{Path: filepath.Join(main, "lib.go"), Line: 3, Col: 5}
	if _, err := h.References(ctx, in, snapOf(t, in.Path)); !errors.Is(err, lookup.ErrNoIdent) {
		t.Fatalf("References in a comment = %v, want ErrNoIdent", err)
	}

	// A second worktree joins the same gopls as a new folder.
	defB := h.answer(t, lookup.Loc{Path: filepath.Join(wt, "b.go"), Line: 3, Col: 6})
	if len(defB.Locs) != 1 || defB.Locs[0].Path != filepath.Join(wt, "b.go") {
		t.Fatalf("Definition in the worktree = %+v", defB)
	}
	if len(h.repos) != 1 {
		t.Fatalf("%d repos", len(h.repos))
	}
}
