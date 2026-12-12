//go:build darwin || linux

package filestore

// R109 at the store: the held folder (At) against what the path names now,
// on the real kernel in the test's temporary directory.

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
)

func r109Tree(t *testing.T, files map[string]string) string {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range files {
		p := filepath.Join(top, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return top
}

// r109Bind reads name the way a document opens it and returns the folder
// the read held (the document's reference).
func r109Bind(t *testing.T, l Local, name string) At {
	t.Helper()
	ctx, b := Bind(context.Background())
	if _, _, err := l.Read(ctx, name); err != nil {
		t.Fatal(err)
	}
	a, err := b.Take()
	if err != nil || !a.Valid() {
		t.Fatalf("no folder held for %s: %v", name, err)
	}
	return a
}

func r109Write(l Local, a At, name, text string) error {
	ctx := WithAt(context.Background(), a)
	_, id, err := l.Read(ctx, name)
	if err != nil {
		return err
	}
	e, _ := id.Expect()
	_, err = l.Replace(ctx, name, e, sha256.Sum256([]byte(text)), []byte(text), Options{})
	return err
}

// goneSys is the host whose volume went away under a held folder: once
// set, Fstat of the folder's descriptor fails as an unmounted disk's does.
type goneSys struct {
	sys
	fd   atomic.Int64
	gone atomic.Bool
}

func (g *goneSys) Fstat(fd int) (stat, error) {
	if g.gone.Load() && int64(fd) == g.fd.Load() {
		return stat{}, syscall.ENXIO
	}
	return g.sys.Fstat(fd)
}

// B2(b): a volume gone under the held folder (a share or disk image
// remounted) is Gone, never Same, and nothing is read or written through
// it as if it were.
func TestR109WhereGoneWhenVolumeFails(t *testing.T) {
	top := r109Tree(t, map[string]string{"dir/a.go": "one\n"})
	g := &goneSys{sys: hostSys()}
	l := Local{sys: g}
	name := filepath.Join(top, "dir", "a.go")
	a := r109Bind(t, l, name)
	defer a.Release()
	g.fd.Store(int64(a.Dir.fd))
	if p, err := a.Where(name); p != Same {
		t.Fatalf("before: Where = %v (%v), want same", p, err)
	}
	g.gone.Store(true)
	if p, _ := a.Where(name); p != Gone {
		t.Fatalf("volume gone: Where = %v, want gone", p)
	}
}

// B3: an entry missing from a live folder that was renamed is not proof
// the folder was removed: Moved, whether the file was deleted from it or
// never existed there (a new file). Only a folder really removed is
// Removed.
func TestR109MissingEntryInLiveRenamedFolderIsMoved(t *testing.T) {
	for _, c := range []struct {
		what  string
		after func(top string) error
	}{
		{"file deleted in the renamed folder", func(top string) error {
			return os.Remove(filepath.Join(top, "dir_orig", "a.go"))
		}},
		{"renamed folder holds only another file", func(top string) error {
			if err := os.Remove(filepath.Join(top, "dir_orig", "a.go")); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(top, "dir_orig", "new.go"), []byte("x"), 0o644)
		}},
	} {
		t.Run(c.what, func(t *testing.T) {
			top := r109Tree(t, map[string]string{"dir/a.go": "same\n"})
			l := Local{}
			name := filepath.Join(top, "dir", "a.go")
			a := r109Bind(t, l, name)
			defer a.Release()
			if err := os.Rename(filepath.Join(top, "dir"), filepath.Join(top, "dir_orig")); err != nil {
				t.Fatal(err)
			}
			if err := c.after(top); err != nil {
				t.Fatal(err)
			}
			// The path now names a new folder whose a.go holds the same bytes.
			if err := os.MkdirAll(filepath.Join(top, "dir"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, []byte("same\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if p, _ := a.Where(name); p != Moved {
				t.Fatalf("Where = %v, want moved (the held folder is alive, renamed)", p)
			}
		})
	}
	t.Run("folder removed", func(t *testing.T) {
		top := r109Tree(t, map[string]string{"dir/a.go": "same\n"})
		l := Local{}
		name := filepath.Join(top, "dir", "a.go")
		a := r109Bind(t, l, name)
		defer a.Release()
		if err := os.RemoveAll(filepath.Join(top, "dir")); err != nil {
			t.Fatal(err)
		}
		if p, _ := a.Where(name); p != Removed {
			t.Fatalf("Where = %v, want removed", p)
		}
		if err := os.MkdirAll(filepath.Join(top, "dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if p, _ := a.Where(name); p != Removed {
			t.Fatalf("recreated: Where = %v, want removed", p)
		}
	})
}

// B1 at the store: the document's reference dropped (Close) while a save
// holds its own; another folder opened meanwhile gets another descriptor,
// and the save lands in the folder it held, never in the new one.
func TestR109ReleaseUnderRunningSaveKeepsFolder(t *testing.T) {
	top := r109Tree(t, map[string]string{"dir1/new.go": "one\n", "dir2/x.go": "x\n"})
	l := Local{}
	n1 := filepath.Join(top, "dir1", "new.go")
	a := r109Bind(t, l, n1) // the document's reference
	if !a.Acquire() {       // the save's own
		t.Fatal("acquire")
	}
	fd := a.Dir.fd
	a.Release() // Close: the document's reference only
	b := r109Bind(t, l, filepath.Join(top, "dir2", "x.go"))
	defer b.Release()
	if b.Dir.fd == fd {
		t.Fatalf("a second folder got the descriptor %d of a folder a save still holds", fd)
	}
	if err := r109Write(l, a, n1, "saved\n"); err != nil {
		t.Fatal(err)
	}
	a.Release() // the save ends
	if got, _ := os.ReadFile(n1); string(got) != "saved\n" {
		t.Fatalf("dir1/new.go = %q, want the save", got)
	}
	if _, err := os.Stat(filepath.Join(top, "dir2", "new.go")); err == nil {
		t.Fatal("the save landed in dir2")
	}
	if a.Acquire() {
		t.Fatal("folder still held after its last reference")
	}
}
