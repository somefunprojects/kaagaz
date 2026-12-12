package lookup

// Round 2 review, Q4: the walk (Lookup: walk-first mode, a remote answer)
// runs finish too, so a proved spec is no longer Stale there either: the
// same hit as the fast path, same line and unconverted column; only the
// Stale mark and the "not proved fresh" note go. This pins that the two
// agree, and that an unproved spec still walks Stale in both.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func TestZZPkgReview2WalkAgreesWithFast(t *testing.T) {
	for _, c := range []struct {
		name, src string
		line, col int
		proved    bool
	}{
		{"proved", "package p\n\nimport \"x/types\"\n\nvar _ types.UID\n", 3, 8, true},
		{"v2 walks", "package p\n\nimport \"x/types/v2\"\n\nvar _ types.UID\n", 3, 8, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(c.src), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
				t.Fatal(string(out), err)
			}
			ws, err := workspace.Open(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ws.Refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			svc := New(ws, specLS{Loc{Path: filepath.Join(root, "a.go"), Line: c.line, Col: c.col, Unconverted: true}}).(Fast)
			req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 5, Col: 7}, Name: "types", Budget: time.Minute}
			walk, err := svc.Lookup(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			fast, conf, err := svc.LookupFast(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if len(walk.Hits) != 1 || len(fast.Hits) != 1 || walk.Hits[0] != fast.Hits[0] {
				t.Fatalf("walk %+v, fast %+v: want one and the same hit", walk.Hits, fast.Hits)
			}
			if walk.Stale == c.proved || walk.Hits[0].Stale == c.proved || (conf != nil) != c.proved {
				t.Fatalf("walk Stale %v hit Stale %v confirm %v; proved %v", walk.Stale, walk.Hits[0].Stale, conf != nil, c.proved)
			}
		})
	}
}
