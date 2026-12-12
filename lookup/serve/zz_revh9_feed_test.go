package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG. The gate moved inside lookupwire.NewFed, so the feed runs before
// it: an editor whose mode is off still pushes its unsaved Go buffers to
// the front on every question (Front.open routes with question=false, so
// the mode check in use() is skipped and the off handle counts as a user
// of the folder again). Before h9 dt's Refs, Def and Search fed nothing
// while off (the gate sat outside the feed); At fed and answered. Here an off editor
// is asked cmd-click, references, implementations and dt's three: none of
// them may read its buffers to feed them.
func TestZZRevH9OffFeedsNothing(t *testing.T) {
	top := t.TempDir()
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	src := "package x\n\nfunc Two() int { return 2 }\n\nvar _ = Two()\n"
	os.WriteFile(filepath.Join(top, "a.go"), []byte(src), 0o644)
	os.WriteFile(filepath.Join(top, "go.mod"), []byte("module example.com/x\n\ngo 1.21\n"), 0o644)
	t.Setenv("PATH", t.TempDir()) // no gopls
	t.Setenv("GOPATH", t.TempDir())
	var fed atomic.Int32
	bufs := func() []ui.Unsaved {
		fed.Add(1)
		return []ui.Unsaved{{Path: "a.go", Text: snap(src + "\nvar _ = Two()\n")}}
	}
	l, _, h, err := lookups(top, "", bufs, Options{Mode: front.ModeOff})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	ctx := context.Background()
	for _, k := range []ui.LookKind{ui.LookDef, ui.LookRefs, ui.LookImpl} {
		defFunc(l)(ctx, ui.DefRequest{Path: "a.go", Line: 5, Col: 9, Name: "Two", Kind: k})
	}
	l.Refs(ctx, wire.SymbolRequest{Name: "Two"})
	l.Def(ctx, wire.SymbolRequest{Name: "Two"})
	l.Search(ctx, wire.SearchRequest{Pattern: "Two"})
	if n := fed.Load(); n != 0 {
		t.Fatalf("an off editor fed its unsaved buffers %d times (lookups are off: nothing goes to gopls)", n)
	}
}

// BIG, the consequence with a real gopls. Two editors
// of one process on the same worktree: A is off and has an unsaved use.go
// with a second call of Two (line 6); B uses gopls and has nothing unsaved.
// A presses cmd-click (answered "lookups are off"), then B asks for Two's
// references: B's answer must come from the disk, not from the text of an
// editor whose lookups are off. Skips without ~/go/bin/gopls.
func TestZZRevH9OffEditorTextReachesOthersGopls(t *testing.T) {
	home, _ := os.UserHomeDir()
	bin := filepath.Join(home, "go", "bin")
	if _, err := os.Stat(filepath.Join(bin, "gopls")); err != nil {
		t.Skip("gopls not installed at ~/go/bin/gopls")
	}
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lib := "package x\n\nfunc Two() int { return 2 }\n"
	use := "package x\n\nvar _ = Two()\n"
	os.WriteFile(filepath.Join(top, "go.mod"), []byte("module example.com/x\n\ngo 1.21\n"), 0o644)
	os.WriteFile(filepath.Join(top, "lib.go"), []byte(lib), 0o644)
	os.WriteFile(filepath.Join(top, "use.go"), []byte(use), 0o644)
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	unsaved := use + "\nvar _ = Two()\n" // line 5
	lA, _, hA, err := lookups(top, "", func() []ui.Unsaved {
		return []ui.Unsaved{{Path: "use.go", Text: snap(unsaved)}}
	}, Options{Mode: front.ModeOff})
	if err != nil {
		t.Fatal(err)
	}
	defer hA.Release()
	lB, _, hB, err := lookups(top, "", nil, Options{Mode: front.ModeGopls})
	if err != nil {
		t.Fatal(err)
	}
	defer hB.Release()
	ctx := context.Background()
	if res, _ := defFunc(lA)(ctx, ui.DefRequest{Path: "use.go", Line: 3, Col: 9, Name: "Two", Kind: ui.LookDef}); hits(res) != 0 {
		t.Fatalf("the off editor answered: %+v", res)
	}
	res, err := defFunc(lB)(ctx, ui.DefRequest{Path: "lib.go", Line: 3, Col: 6, Name: "Two", Kind: ui.LookRefs})
	if err != nil || res.Layer != wire.LayerGopls {
		t.Skipf("gopls did not answer: %+v %v", res, err)
	}
	if got := hitsOf(res); strings.Contains(got, "use.go:5") {
		t.Fatalf("B's gopls answered from the unsaved text of editor A, whose lookups are off: %s", got)
	}
}
