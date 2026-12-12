package lookup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// BIG: index/lookup/service.go:198-199 (whyNotFast) checks h.Fed == FedMoved (-1)
// to emit "walked: file changed". However, finish.go:164-168 also sets h.Fed = -1
// whenever r.Dirty[h.Path] == -1 (an unsaved buffer too large to feed to gopls,
// or whose Open failed: lookup/serve/serve.go:469-475,488-495). Because no overlay
// was opened in front.ov, leg 1 succeeds and finish marks the target hit stale with
// h.Fed == -1, colliding with FedMoved and falsely reporting "walked: file changed"
// when zero files changed on disk.
func TestZZWhyReview2UnfedDirtyTargetNotFileChanged(t *testing.T) {
	root, ws := whyReviewRepo(t, map[string]string{
		"a.go": "package p\n\nvar _ = Alpha\n",
		"b.go": "package p\n\nvar Alpha = 1\n",
	})
	// Neither a.go nor b.go changes on disk at all.
	ans := Answer{Locs: []Loc{{Path: filepath.Join(root, "b.go"), Line: 3, Col: 5}}}
	ls := &whyReviewLS{
		leg1: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
		leg2: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
	}
	svc := New(ws, ls).(Fast)
	req := Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "a.go", Line: 3, Col: 9},
		Name:   "Alpha",
		Dirty:  map[string]int64{"b.go": -1}, // unsaved, not fed (> MaxFile or refused)
		Budget: time.Minute,
	}
	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil || conf != nil {
		t.Fatalf("LookupFast: conf=%v err=%v", conf != nil, err)
	}
	if got := whyReviewLastNote(res.Notes); got == NoteWalked+"file changed" {
		t.Fatalf("unfed unsaved target (r.Dirty[b.go]==-1, disk unchanged) reported %q (notes=%q)", got, res.Notes)
	}
}

// BIG: index/lookup/service.go:154-155 labels every !last.Unchanged(at.Path)
// for a file in last.Files as "walked: file changed". Snapshot.Unchanged
// (index/workspace/workspace.go:868-872) also returns false when readNow fails
// with errNestedRoot because a nested .git appeared in a parent directory, even
// though the clicked file's bytes on disk are completely unchanged.
func TestZZWhyReview2NestedGitNotFileChanged(t *testing.T) {
	root, ws := whyReviewRepo(t, map[string]string{
		"sub/a.go": "package p\n\nvar _ = Alpha\n",
		"b.go":     "package p\n\nvar Alpha = 1\n",
	})
	// A nested .git appears in sub/; neither sub/a.go nor b.go changes a byte.
	if err := os.MkdirAll(filepath.Join(root, "sub", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	ans := Answer{Locs: []Loc{{Path: filepath.Join(root, "b.go"), Line: 3, Col: 5}}}
	ls := &whyReviewLS{
		leg1: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
		leg2: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
	}
	svc := New(ws, ls).(Fast)
	req := Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "sub/a.go", Line: 3, Col: 9},
		Name:   "Alpha",
		Budget: time.Minute,
	}
	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil || conf != nil {
		t.Fatalf("LookupFast: conf=%v err=%v", conf != nil, err)
	}
	if got := whyReviewLastNote(res.Notes); got != NoteWalkedOther {
		t.Fatalf("nested .git with unchanged file bytes: last note = %q, want %q (notes=%q)", got, NoteWalkedOther, res.Notes)
	}
}
