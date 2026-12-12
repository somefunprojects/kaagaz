package changeset_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// counted is gitguard.Blobs, counting the ids it is asked for and the
// blobs it answers.
func counted(asked, answered *atomic.Int64) changeset.BlobReader {
	return func(ctx context.Context, gitDir string, ids []string, sizes []int64) ([][]byte, []error, error) {
		d, e, err := gitguard.Blobs(ctx, gitDir, ids, sizes)
		asked.Add(int64(len(ids)))
		for _, x := range e {
			if x == nil {
				answered.Add(1)
			}
		}
		return d, e, err
	}
}

// R117 B: a load given git's reader (Options.BaseBlobs) holds the same
// base bytes the object reader's load holds, in every shape of
// TestR117BBaseBytesShapes, and every one of them is git's answer; where
// git's reader cannot answer (it fails for every blob, as when it cannot
// run) the object reader reads them, the same. (Git's list itself needs
// git since R117 B 3c, R104, so PATH stays.)
func TestR117BBaseBytesFromGit(t *testing.T) {
	needGit(t)
	for _, tc := range []struct{ name, format, sub string }{{"sha1", "sha1", ""}, {"sha1-subroot", "sha1", "pkg"}, {"sha256", "sha256", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			top := r117bRepo(t, tc.format)
			root := filepath.Join(top, tc.sub)
			load := func(o changeset.Options) map[string][]byte {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				o.Confine = tc.sub != ""
				o.Git = gitsource.Git
				cs, err := changeset.Load(ctx, root, "HEAD", "", o)
				if err != nil {
					t.Fatal(err)
				}
				out := map[string][]byte{}
				for _, fc := range cs.Files {
					if fc.OldPath != "" && fc.Old.Mode != 0 && fc.Old.Mode != changeset.ModeGitlink {
						if fc.Old.Data == nil && fc.Old.Size > 0 {
							t.Errorf("%s: base not held", fc.OldPath)
						}
						out[fc.OldPath] = fc.Old.Data
					}
				}
				return out
			}
			same := func(what string, a, b map[string][]byte) {
				t.Helper()
				if len(a) != len(b) {
					t.Fatalf("%s: %d held, the object reader's load %d", what, len(a), len(b))
				}
				for p, x := range b {
					if !bytes.Equal(a[p], x) {
						t.Errorf("%s %s: %q, the object reader's %q", what, p, a[p], x)
					}
				}
			}
			reader := load(changeset.Options{})
			var asked, answered atomic.Int64
			same("git", load(changeset.Options{BaseBlobs: counted(&asked, &answered)}), reader)
			if n := int64(len(reader)); asked.Load() != n || answered.Load() != n {
				t.Errorf("git was asked for %d blobs and answered %d, of %d held", asked.Load(), answered.Load(), n)
			}
			var failed atomic.Int64
			cannot := func(_ context.Context, _ string, ids []string, _ []int64) ([][]byte, []error, error) {
				failed.Add(int64(len(ids)))
				errs := make([]error, len(ids))
				for k := range errs {
					errs[k] = errors.New("git cannot run")
				}
				return make([][]byte, len(ids)), errs, errors.New("git cannot run")
			}
			same("no git reader", load(changeset.Options{BaseBlobs: cannot}), reader)
			if n := int64(len(reader)); failed.Load() != n {
				t.Errorf("the failing reader was asked for %d blobs, of %d held", failed.Load(), n)
			}
		})
	}
}

// TestBaseBytesAreThePinnedBlobs on git's reader: the four big fixtures,
// every held base side git's answer and equal to `git cat-file` of the
// pinned blob. KAAGAZ_FIXTURES only (scripts/bprobe).
func TestR117BFixtureBasesFromGit(t *testing.T) {
	dir := os.Getenv("KAAGAZ_FIXTURES")
	if dir == "" {
		t.Skip("KAAGAZ_FIXTURES not set: real-repository check only")
	}
	for _, name := range []string{"bun-restructure", "genproto-regen", "bun-zig2rust", "genproto-apiv2"} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(dir, name)
			if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
				t.Skipf("no fixture at %s", root)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			var asked, answered atomic.Int64
			cs, err := changeset.Load(ctx, root, "HEAD", "", changeset.Options{Git: gitsource.Git, Deadline: time.Second, MaxScans: 3, BaseBlobs: counted(&asked, &answered)})
			if err != nil {
				t.Fatal(err)
			}
			var held []*changeset.FileChange
			for _, fc := range cs.Files {
				if fc.OldPath == "" || fc.Old.Mode == 0 || fc.Old.Mode == changeset.ModeGitlink || fc.Old.Data == nil && fc.Old.Size > 0 {
					continue
				}
				if strings.ContainsAny(fc.OldPath, "\n\r") {
					t.Fatalf("premise: %q cannot be named on cat-file's input", fc.OldPath)
				}
				held = append(held, fc)
			}
			paths := map[string]bool{} // a rename's or copy's source is one base side for two changes
			for _, fc := range held {
				paths[fc.OldPath] = true
			}
			if len(held) == 0 || answered.Load() != int64(len(paths)) || asked.Load() != answered.Load() {
				t.Fatalf("git asked %d, answered %d, of %d base sides held", asked.Load(), answered.Load(), len(paths))
			}
			blobs := catFile(t, ctx, root, cs.Base.ID, held)
			for i, fc := range held {
				got := fc.Old.Data
				if got == nil {
					got = []byte{}
				}
				if !bytes.Equal(got, blobs[i]) {
					t.Errorf("%s: %d bytes held, git's blob %d (first difference at byte %d)", fc.OldPath, len(got), len(blobs[i]), firstDiff(got, blobs[i]))
				}
			}
			t.Logf("%s: %d held, every one git's answer and its blob", name, len(held))
		})
	}
}
