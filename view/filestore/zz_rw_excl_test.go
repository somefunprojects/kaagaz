//go:build darwin || linux

package filestore

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// SMALL: Local{Root: root}.Replace with Expect.Exclusive and a relative path
// calls namedAsIs, which resolves relative paths against os.Getwd() instead
// of l.Root, falsely refusing a valid empty path as ErrOtherFile ("a
// symbolic link is at the name").
func TestZZRWExclusiveRelativePathWithRoot(t *testing.T) {
	root := exclTop(t)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	l := Local{Root: root}
	data := []byte("mine\n")
	_, err := l.Replace(context.Background(), filepath.Join("sub", "a.go"), Expect{Absent: true, Exclusive: true}, sha256.Sum256(data), data, Options{})
	if err != nil {
		t.Fatalf("SMALL: Local{Root}.Replace(Exclusive) with relative path failed on empty dir: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "sub", "a.go")); err != nil || string(b) != "mine\n" {
		t.Fatalf("file not created: err=%v data=%q", err, b)
	}
}

// SMALL: Local.Replace with Expect.Exclusive calls l.resolve before
// namedAsIs, so it follows a symlink at the final component. A dangling
// symlink into a missing folder, a symlink loop, or a symlink pointing
// outside Local.Root fails with ENOENT/ELOOP/ErrOutside instead of
// ErrOtherFile (violating "a symlink included, and is never followed").
func TestZZRWExclusiveSymlinkNeverFollowedReturnsOtherFile(t *testing.T) {
	cases := []struct {
		name string
		root bool
		mk   func(t *testing.T, top, p string)
	}{
		{"dangling to missing dir", false, func(t *testing.T, _, p string) {
			if err := os.Symlink("missing/b.go", p); err != nil {
				t.Fatal(err)
			}
		}},
		{"self loop", false, func(t *testing.T, _, p string) {
			if err := os.Symlink("a.go", p); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink outside Root", true, func(t *testing.T, top, p string) {
			outside := filepath.Join(filepath.Dir(top), "outside.go")
			if err := os.Symlink(outside, p); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			top := exclTop(t)
			p := filepath.Join(top, "a.go")
			tc.mk(t, top, p)
			l := Local{}
			if tc.root {
				l.Root = top
			}
			_, err := exclWrite(l, p, "mine\n")
			if !errors.Is(err, ErrOtherFile) {
				t.Fatalf("SMALL: Expect.Exclusive over %s returned %v, want ErrOtherFile", tc.name, err)
			}
		})
	}
}
