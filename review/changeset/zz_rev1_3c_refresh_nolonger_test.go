package changeset

import (
	"context"
	"testing"
)

// R117 B 3c review (round 1): Refresh on a file in base that is no longer
// tracked (git rm --cached) overwrites its WorkUntracked key in listed.keys
// with WorkChanged (fromgit.go:1208), so Moved immediately reports the file as
// changed since loaded when nothing changed on disk.
func TestZZRev1_3c_RefreshNoLongerTrackedMoved(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "one\n")
	base := r.commit()
	r.git("rm", "--cached", "a.txt")
	r.write("a.txt", "two\n")

	ctx := context.Background()
	cs, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	r.write("a.txt", "three\n")
	got, err := cs.Refresh(ctx, []string{"a.txt"}, nil, nil)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	cold, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	mg, err := got.Moved(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mc, err := cold.Moved(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if mg != mc {
		t.Fatalf("Moved right after Refresh on no-longer-tracked file: refresh=%q cold=%q", mg, mc)
	}
}
