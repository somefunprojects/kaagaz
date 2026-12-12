package reviewdoc

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
)

// R117 B hiding #5, front's ruling (b): `git init pkg` in a tracked
// folder, then an edit in pkg. pkg/.git is the .git metadata row (shown,
// never read, under Internals), and with every tickable item ticked the
// review is done.
func TestR117bHidingInitPkgMetadataRowStillDone(t *testing.T) {
	dir, base := zzHidRepo(t, map[string]string{"a.txt": "a\n", "pkg/p.txt": "p\n"}, nil)
	zzHidGit(t, dir, "init", "-q", "pkg")
	zzHidWrite(t, dir, "pkg/p.txt", "p, edited\n")
	cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git, BaseBlobs: gitguard.Blobs})
	if err != nil {
		t.Fatal(err)
	}
	var meta bool
	for _, fc := range cs.Files {
		meta = meta || fc.Path() == "pkg/.git" && len(fc.Changes) == 1 && fc.Changes[0].Kind == changeset.KindNested
	}
	if !meta {
		t.Fatalf("no .git metadata row at pkg/.git: %d rows", len(cs.Files))
	}
	s, err := Open(NewMemStore(), build(t, gounits.Split(cs)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range s.Doc().Items {
		if it.State != Unmarkable {
			if err := s.Mark(it.Content); err != nil {
				t.Fatalf("mark %v: %v", it.Content, err)
			}
		}
	}
	if p := s.Doc().Progress(); !p.Done() || p.Internals == 0 {
		t.Errorf("every tickable item ticked: Done %v, Internals %d, want done with the .git row under Internals (%s)", p.Done(), p.Internals, p)
	}
}
