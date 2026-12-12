package changeset

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZZCMBaseFileEdgeCases(t *testing.T) {
	ctx := context.Background()

	t.Run("subdirectory and symlinked repo root match Load", func(t *testing.T) {
		r := newRepoT(t)
		r.write("sub/a.go", "package sub\nvar X = 1\n")
		r.commit()
		r.write("sub/a.go", "package sub\nvar X = 2\n")

		// Subdirectory root directly.
		sub := filepath.Join(r.dir, "sub")
		data, _, err := BaseFile(ctx, sub, "HEAD", "a.go", 1<<20)
		if err != nil || string(data) != "package sub\nvar X = 1\n" {
			t.Fatalf("sub BaseFile: %q, %v", data, err)
		}

		// Symlink to repo root.
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(r.dir, link); err != nil {
			t.Fatal(err)
		}
		data, _, err = BaseFile(ctx, link, "HEAD", "sub/a.go", 1<<20)
		if err != nil || string(data) != "package sub\nvar X = 1\n" {
			t.Fatalf("symlink root BaseFile: %q, %v", data, err)
		}

		// Symlink to subdirectory inside repo: compare Load vs BaseFile.
		subLink := filepath.Join(t.TempDir(), "sublink")
		if err := os.Symlink(sub, subLink); err != nil {
			t.Fatal(err)
		}
		_, loadErr := Load(ctx, subLink, "HEAD", "", Options{Git: testGit})
		_, _, baseErr := BaseFile(ctx, subLink, "HEAD", "a.go", 1<<20)
		if (loadErr == nil) != (baseErr == nil) {
			t.Errorf("symlink to subdir: Load err=%v vs BaseFile err=%v", loadErr, baseErr)
		}
	})

	t.Run("non-regular entries return ErrNotInBase", func(t *testing.T) {
		r := newRepoT(t)
		r.write("dir/x.txt", "x\n")
		if err := os.Symlink("dir/x.txt", filepath.Join(r.dir, "sym")); err != nil {
			t.Fatal(err)
		}
		r.commit()

		for _, name := range []string{"missing.go", "dir", "sym", "../outside", "/abs"} {
			if _, _, err := BaseFile(ctx, r.dir, "HEAD", name, 1<<20); !errors.Is(err, ErrNotInBase) {
				t.Errorf("%q: err = %v, want ErrNotInBase", name, err)
			}
		}
	})

	t.Run("missing blob returns error not ErrNotInBase", func(t *testing.T) {
		r := newRepoT(t)
		r.write("a.txt", "hello\n")
		r.commit()
		oid := strings.TrimSpace(r.git("rev-parse", "HEAD:a.txt"))
		if err := os.Remove(filepath.Join(r.dir, ".git", "objects", oid[:2], oid[2:])); err != nil {
			t.Fatal(err)
		}
		_, _, err := BaseFile(ctx, r.dir, "HEAD", "a.txt", 1<<20)
		if err == nil || errors.Is(err, ErrNotInBase) {
			t.Fatalf("missing blob: err = %v, want non-ErrNotInBase error", err)
		}
	})

	t.Run("ref move seen immediately by BaseFile", func(t *testing.T) {
		r := newRepoT(t)
		r.write("a.txt", "v1\n")
		r.commit()
		d1, k1, err := BaseFile(ctx, r.dir, "HEAD", "a.txt", 1<<20)
		if err != nil || string(d1) != "v1\n" {
			t.Fatalf("v1: %q, %v", d1, err)
		}
		r.write("a.txt", "v2\n")
		r.commit()
		d2, k2, err := BaseFile(ctx, r.dir, "HEAD", "a.txt", 1<<20)
		if err != nil || string(d2) != "v2\n" || k2 == k1 {
			t.Fatalf("v2: %q, k1=%s k2=%s, %v", d2, k1, k2, err)
		}
	})

	t.Run("max bytes refused", func(t *testing.T) {
		r := newRepoT(t)
		r.write("big.txt", strings.Repeat("a", 1024))
		r.commit()
		if _, _, err := BaseFile(ctx, r.dir, "HEAD", "big.txt", 100); err == nil || errors.Is(err, ErrNotInBase) {
			t.Fatalf("over max: err = %v", err)
		}
	})
}
