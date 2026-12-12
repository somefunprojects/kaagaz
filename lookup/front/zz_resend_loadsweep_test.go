package front

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// BIG: lookup/front/query.go:255-269 (recheck's load sweep) only stats files
// present in f.sent (the snapshot walked before AddFolders). If a Go file y.go
// did not exist at the walk, is created during the folder's first load (e.g., a
// branch switch adds y.go while gopls loads), gopls loads y.go into the package.
// When y.go is deleted before the next walk (branch switched back), the load
// sweep never checks it, later walks match f.sent with no y.go, no FileDeleted
// is ever sent, and real gopls keeps answering from the deleted y.go forever.
func TestZZResendLoadSweepCreatedThenDeletedFile(t *testing.T) {
	home, _ := os.UserHomeDir()
	bin := filepath.Join(home, "go", "bin", "gopls")
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("gopls not found at %s: %v", bin, err)
	}
	ctx := context.Background()
	root := realTemp(t)
	write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
	write(t, filepath.Join(root, "a.go"), "package p\n\nvar _ = T{}.M\n")
	write(t, filepath.Join(root, "x.go"), "package p\n\ntype U struct{}\nfunc (U) M() {}\ntype T struct{ U }\n")

	at := lookup.Loc{Path: filepath.Join(root, "a.go"), Line: 3, Col: 13}
	// Walk before y.go exists: snap1 (and f.sent after AddFolders) does not contain y.go.
	snap1 := snapOf(t, at.Path)

	// Between the walk and the first load, y.go appears (shadowing U.M with T.M).
	yPath := filepath.Join(root, "y.go")
	write(t, yPath, "package p\n\nfunc (T) M() {}\n")

	fr := newHooked(t, Options{Binary: bin})
	h := fr.Handle(root, ModeGopls, nil)
	ans1, err := h.Definition(ctx, at, snap1)
	if err != nil {
		t.Fatalf("first load Definition: %v", err)
	}
	if len(ans1.Locs) != 1 || filepath.Base(ans1.Locs[0].Path) != "y.go" {
		t.Fatalf("premise failed: expected gopls to load y.go during first load, got %+v", ans1.Locs)
	}

	// Branch switched back: y.go is deleted before the next walk.
	if err := os.Remove(yPath); err != nil {
		t.Fatal(err)
	}

	ans2, err := h.Definition(ctx, at, snapOf(t, at.Path))
	if err != nil {
		t.Fatalf("second Definition: %v", err)
	}
	if len(ans2.Locs) != 1 || filepath.Base(ans2.Locs[0].Path) != "x.go" || ans2.Locs[0].Line != 4 {
		t.Fatalf("after y.go deleted, gopls still answers from deleted y.go (missed by load sweep): locs = %+v, want x.go:4", ans2.Locs)
	}
}
