package changeset_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// Review round 3 of R117 B (d0019a054..562992628): readAll's hash check.

// bytes3Load loads top against HEAD and returns each base side's bytes
// (or "ERR" for one with an error), keyed by path.
func bytes3Load(t *testing.T, ctx context.Context, top string, blobs changeset.BlobReader) (map[string]string, error) {
	t.Helper()
	cs, err := changeset.Load(ctx, top, "HEAD", "", changeset.Options{Git: gitsource.Git, BaseBlobs: blobs})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, fc := range cs.Files {
		if fc.OldPath == "" || fc.Old.Mode == 0 || fc.Old.Mode == changeset.ModeGitlink {
			continue
		}
		switch {
		case fc.Old.Data == nil && fc.Old.Size > 0:
			out[fc.OldPath] = "ERR"
		default:
			out[fc.OldPath] = string(fc.Old.Data)
		}
	}
	return out, nil
}

// A base blob held twice: packed (good) and loose (other bytes of the
// same size: damaged or forged). git (2.54) reads the loose copy first
// and does not verify it: cat-file answers the forged bytes. The object
// reader reads packs first and verifies: the good bytes. Promise: the
// same base bytes as the object reader's in every case; here the load
// with git's reads says the base cannot be read instead.
func TestZZR117bBytes3ForgedLooseCopy(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	top := filepath.Join(dir, "top")
	r117bGit(t, dir, "init", "-q", "-b", "main", top)
	r117bGit(t, top, "config", "gc.auto", "0")
	if err := os.WriteFile(filepath.Join(top, "a.txt"), []byte("good bytes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r117bGit(t, top, "add", "-A")
	r117bGit(t, top, "commit", "-q", "-m", "base")
	good := strings.TrimSpace(r117bGit(t, top, "rev-parse", "HEAD:a.txt"))
	cmd := testgit.Command("", "pack-objects", "-q", filepath.Join(top, ".git", "objects", "pack", "pack"))
	cmd.Dir = top
	cmd.Stdin = strings.NewReader(good + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	loose := filepath.Join(top, ".git", "objects", good[:2], good[2:])
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write([]byte("blob 11\x00forged one\n"))
	zw.Close()
	os.Chmod(loose, 0o644)
	if err := os.WriteFile(loose, z.Bytes(), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "a.txt"), []byte("the working tree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := r117bGit(t, top, "cat-file", "blob", good); got != "forged one\n" {
		t.Fatalf("premise: git reads %q for %s, not the loose copy", got, good)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	want, err := bytes3Load(t, ctx, top, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want["a.txt"] != "good bytes\n" {
		t.Fatalf("premise: the object reader reads %q", want["a.txt"])
	}
	got, err := bytes3Load(t, ctx, top, gitguard.Blobs)
	if err != nil {
		t.Fatal(err)
	}
	if got["a.txt"] != want["a.txt"] {
		t.Errorf("a.txt base with git's reads: %q; the object reader reads %q", got["a.txt"], want["a.txt"])
	}
}
