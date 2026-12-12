package filestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalSymlinkDotDotPOSIX(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "ws")
	for _, d := range []string{
		filepath.Join(root, "d1", "d2"),
		filepath.Join(root, "outside"),
		filepath.Join(base, "outside"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "outside", "secret.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "outside", "secret.txt"), []byte("OUTSIDE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("d1/d2", filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a/../../outside/secret.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a/../../outside/new.txt", filepath.Join(root, "newlink")); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	st := Local{}
	data, _, err := st.Read(ctx, filepath.Join(root, "link"))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if string(data) != "inside" {
		t.Fatalf("Read(link) = %q, want %q", data, "inside")
	}

	want := []byte("created-inside")
	if _, err := st.Replace(ctx, filepath.Join(root, "newlink"), Expect{Absent: true}, sha256.Sum256(want), want, Options{}); err != nil {
		t.Fatalf("Replace(newlink): %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "outside", "new.txt")); err == nil {
		t.Fatal("Replace created file outside root")
	}
	got, err := os.ReadFile(filepath.Join(root, "outside", "new.txt"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("inside new.txt = %q, %v; want %q", got, err, want)
	}
}

func TestLocalConfinedRootRejectsEscapes(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "ws")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{
		filepath.Join(root, "d1", "d2"),
		filepath.Join(root, "sub"),
		outside,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("d1/d2", filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a/../../../outside/secret.txt", filepath.Join(root, "escape_rel")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "escape_abs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "sub", "ok.txt"), filepath.Join(root, "inside_abs")); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	st := Local{Root: root}

	// Valid in-root absolute symlink succeeds.
	if data, _, err := st.Read(ctx, filepath.Join(root, "inside_abs")); err != nil || string(data) != "ok" {
		t.Fatalf("Read(inside_abs) = %q, %v; want ok", data, err)
	}

	for _, bad := range []string{
		filepath.Join(outside, "secret.txt"),
		filepath.Join(root, "escape_rel"),
		filepath.Join(root, "escape_abs"),
		filepath.Join(root, "sub", "..", "..", "outside", "secret.txt"),
		filepath.Join(root, "sub", "bad\x00.txt"),
	} {
		if data, _, err := st.Read(ctx, bad); !errors.Is(err, ErrOutside) {
			t.Errorf("Read(%q) = %q, %v; want ErrOutside", bad, data, err)
		}
		if _, err := st.Stat(ctx, bad); !errors.Is(err, ErrOutside) {
			t.Errorf("Stat(%q) err = %v; want ErrOutside", bad, err)
		}
		h := sha256.Sum256([]byte("x"))
		if _, err := st.Replace(ctx, bad, Expect{Absent: true}, h, []byte("x"), Options{}); !errors.Is(err, ErrOutside) {
			t.Errorf("Replace(%q) err = %v; want ErrOutside", bad, err)
		}
	}
}

func TestLocalConfinedTOCTOUParentSwap(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "ws")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "f.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "f.txt"), []byte("OUTSIDE"), 0o644); err != nil {
		t.Fatal(err)
	}

	swapped := false
	tap := &tapSys{
		sys: hostSys(),
		before: func(_ int, call string) {
			// Inject the directory -> symlink swap right after Fstatat("sub")
			// saw a real directory and right before OpenDirat("sub") runs.
			if !swapped && call == "OpenDirat sub" {
				swapped = true
				_ = os.Rename(filepath.Join(root, "sub"), filepath.Join(root, "sub-old"))
				_ = os.Symlink(outside, filepath.Join(root, "sub"))
			}
		},
	}

	st := Local{Root: root, sys: tap}
	data, _, err := st.Read(context.Background(), filepath.Join(root, "sub", "f.txt"))
	if !swapped {
		t.Fatal("expected OpenDirat sub hook to fire")
	}
	if bytes.Contains(data, []byte("OUTSIDE")) {
		t.Fatalf("Read escaped workspace after parent swap: got %q", data)
	}
	if !errors.Is(err, ErrOutside) {
		t.Fatalf("Read after parent swap err = %v, want ErrOutside", err)
	}
	if _, err := st.ReadDir(filepath.Join(root, "sub")); !errors.Is(err, ErrOutside) {
		t.Fatalf("ReadDir after parent swap err = %v, want ErrOutside", err)
	}
}
