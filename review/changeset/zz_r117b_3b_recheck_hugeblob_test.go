package changeset_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// R117 B 3b re-check (reviewer): ffb9e0c65 promises the bytes read are
// checked against git's blob id "for every file git gave a blob ID".
// A file over HugeBytes has no bytes kept, so it is never checked: put
// back to the base's bytes (mtime kept) after git's list, it reads as
// the base and drops out of the rows instead of changed during scan.
func TestZZR117b3bRecheckHugeFileBytesNotGitsBlobIsTorn(t *testing.T) {
	f := newWalkFix(t)
	base := strings.Repeat("base line\n", 200)
	f.write("f.txt", base)
	f.write("g.txt", "g\n")
	f.commit()
	f.write("f.txt", strings.Repeat("edited line\n", 200))
	f.write("g.txt", "edited\n")
	fi, err := os.Stat(f.abs("f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	old := fi.ModTime().Add(-time.Hour)
	if err := os.Chtimes(f.abs("f.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	f.git("add", "f.txt")
	g := &hookGit{GitList: gitsource.Git, after: func() {
		if err := os.WriteFile(f.abs("f.txt"), []byte(base), 0o644); err != nil {
			t.Error(err)
		}
		if err := os.Chtimes(f.abs("f.txt"), old, old); err != nil {
			t.Error(err)
		}
	}}
	f.opts.MaxScans = 3
	f.opts.HugeBytes = 100 // both sides of f.txt are huge
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	wantTorn(t, cs, "f.txt")
}
