package front

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// One hover's as-is check allocates the same at 2 Go files and at 20k:
// it compares snap with f.sent in place (hover 2a).
func TestAsIsAllocFlatInGoFiles(t *testing.T) {
	_, root, fr, _ := readyHover(t)
	base := snapOf(t, filepath.Join(root, "a.go"))
	var f *folder
	withLock(&fr.mu, func() { f = fr.folders[root] })
	var cl *goplsclient.Client
	withLock(&f.mu, func() { cl = f.loaded })
	allocs := func(extra int) float64 {
		s := *base
		s.Files = make(map[string]workspace.Blob, len(base.Files)+extra)
		for p, b := range base.Files {
			s.Files[p] = b
		}
		for i := range extra {
			s.Files[fmt.Sprintf("p%03d/f%05d.go", i%100, i)] = workspace.Blob{byte(i), byte(i >> 8), 1}
		}
		sent := map[string]workspace.Blob{}
		for p, b := range s.Files {
			if goRelevant(p) {
				sent[p] = b
			}
		}
		withLock(&f.mu, func() { f.sent = sent })
		if _, err := fr.asIs(context.Background(), f, cl, &s); err != nil {
			t.Fatalf("%d extra: %v", extra, err)
		}
		return testing.AllocsPerRun(20, func() { _, _ = fr.asIs(context.Background(), f, cl, &s) })
	}
	small, large := allocs(0), allocs(20_000)
	t.Logf("as-is check: %.0f allocs at %d Go files, %.0f at %d", small, 2, large, 20_002)
	if large > small+4 {
		t.Fatalf("as-is check allocates with the Go files: %.0f allocs at 2, %.0f at 20k", small, large)
	}
}

// A hover after a Go file changed, was added or was deleted since the last
// send is refused "other", as before hover 2a; a cmd-click sends it and the
// hover answers again.
func TestAsIsRefusesChangedAddedDeleted(t *testing.T) {
	fk, root, _, h := readyHover(t)
	b := filepath.Join(root, "b.go")
	for _, c := range []struct {
		name string
		do   func()
	}{
		{"added", func() { write(t, b, "package a\n\nvar B = 1\n") }},
		{"changed", func() { write(t, b, "package a\n\nvar B = 2\n") }},
		{"deleted", func() {
			if err := os.Remove(b); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		c.do()
		hv := fakeCount(fk, "textDocument/hover")
		if _, err := hoverAt(context.Background(), t, h, root); !notAsIs(err, "other") {
			t.Fatalf("%s since sent: %v", c.name, err)
		}
		if n := fakeCount(fk, "textDocument/hover"); n != hv {
			t.Fatalf("%s: gopls asked %d hovers", c.name, n-hv)
		}
		if _, err := defNow(h, t, root); err != nil { // a cmd-click sends it
			t.Fatal(err)
		}
		if got, err := hoverAt(context.Background(), t, h, root); err != nil || got != "func Hello() int" {
			t.Fatalf("%s, after a cmd-click: %q, %v", c.name, got, err)
		}
	}
}
