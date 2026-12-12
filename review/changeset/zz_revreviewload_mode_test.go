package changeset

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// rev-reviewload (R61): a chmod +x after the load is a change the review
// shows (a fresh load lists a.sh as mode-only), but it leaves size, mtime
// and inode alone; only ctime and the permission bits move. Moved compares
// neither, so the pane keeps "proved complete" for a tree whose review
// would now show one more change.
func TestZZRevReviewLoadModeOnlyChangeIsSeen(t *testing.T) {
	ctx := context.Background()
	r := newRepoT(t)
	full := filepath.Join(r.dir, "a.sh")
	r.write("a.sh", "echo a\n")
	r.commit()
	cs, err := Load(ctx, r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs.Files) != 0 {
		t.Fatalf("just committed: %d changes", len(cs.Files))
	}
	if err := os.Chmod(full, 0o755); err != nil {
		t.Fatal(err)
	}
	fresh, err := Load(ctx, r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh.Files) != 1 || fresh.Files[0].NewPath != "a.sh" {
		t.Fatalf("a fresh load after chmod +x: %d changes, want a.sh mode-only", len(fresh.Files))
	}
	if m, err := cs.Moved(ctx); err != nil || m == "" {
		t.Fatalf("chmod +x after the load: Moved %q, %v; the review of the tree now differs (a.sh %v)", m, err, fresh.Files[0].Status)
	}
}
