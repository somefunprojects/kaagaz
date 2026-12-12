package changeset_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// R117 A paints a file's removed rows from the base bytes the change set
// holds (Old.Data), read by the load, and asks git only for a file it does
// not hold. That is right only while those bytes are the pinned base blob's,
// byte for byte, as git itself gives them: this keeps it so on the four big
// review fixtures (notes/experiments/review-boring-first-advice-2026-11-26.md:
// bun-restructure, genproto-regen, bun-zig2rust, genproto-apiv2), every
// listed file with a base side, against one `git cat-file --batch` pass at
// the change set's own base commit.
//
// Real repositories only: KAAGAZ_FIXTURES is the directory holding them
// (scripts/bigrepo-fixtures makes them under ~/.cache/kaagaz/fixtures); run it with
// scripts/bprobe (heavy). A fixture not there is skipped.
func TestBaseBytesAreThePinnedBlobs(t *testing.T) {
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
			// the loader's first load (ui/review.go), against HEAD
			cs, err := changeset.Load(ctx, root, "HEAD", "", changeset.Options{Git: gitsource.Git, Deadline: time.Second, MaxScans: 3})
			if err != nil {
				t.Fatal(err)
			}
			var held []*changeset.FileChange
			notHeld := 0
			for _, fc := range cs.Files {
				if fc.OldPath == "" || fc.Old.Mode == 0 || fc.Old.Mode == changeset.ModeGitlink {
					continue // no base blob
				}
				if fc.Old.Data == nil && fc.Old.Size > 0 {
					notHeld++ // too large to hold: painted through git's reader
					continue
				}
				if strings.ContainsAny(fc.OldPath, "\n\r") {
					t.Fatalf("premise: %q cannot be named on cat-file's input", fc.OldPath)
				}
				held = append(held, fc)
			}
			if len(held) == 0 {
				t.Fatalf("premise: no file with held base bytes in %d listed", len(cs.Files))
			}
			blobs := catFile(t, ctx, root, cs.Base.ID, held)
			bad := 0
			for i, fc := range held {
				got := fc.Old.Data
				if got == nil {
					got = []byte{}
				}
				if !bytes.Equal(got, blobs[i]) {
					if bad++; bad <= 10 {
						t.Errorf("%s: the change set holds %d bytes of the base, git's blob at %s is %d bytes (first difference at byte %d)",
							fc.OldPath, len(got), cs.Base.ID, len(blobs[i]), firstDiff(got, blobs[i]))
					}
				}
			}
			t.Logf("%s: base %s; %d files listed, %d held and compared (%d differ), %d not held", name, cs.Base.ID, len(cs.Files), len(held), bad, notHeld)
		})
	}
}

// catFile reads <base>:<OldPath> of each file in one git cat-file --batch.
func catFile(t *testing.T, ctx context.Context, root, base string, fcs []*changeset.FileChange) [][]byte {
	t.Helper()
	cmd := testgit.CommandContext(ctx, root, "cat-file", "--batch")
	var in bytes.Buffer
	for _, fc := range fcs {
		fmt.Fprintf(&in, "%s:%s\n", base, fc.OldPath)
	}
	cmd.Stdin = &in
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReaderSize(out, 1<<20)
	blobs := make([][]byte, len(fcs))
	for i, fc := range fcs {
		head, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("cat-file at %s: %v", fc.OldPath, err)
		}
		var oid, typ string
		var size int
		if n, _ := fmt.Sscanf(head, "%s %s %d", &oid, &typ, &size); n != 3 || typ != "blob" {
			t.Fatalf("%s: git has no base blob (%q)", fc.OldPath, strings.TrimSpace(head))
		}
		b := make([]byte, size+1) // the blob and cat-file's newline after it
		if _, err := io.ReadFull(r, b); err != nil {
			t.Fatalf("cat-file at %s: %v", fc.OldPath, err)
		}
		blobs[i] = b[:size]
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	return blobs
}

func firstDiff(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}
