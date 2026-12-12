//go:build darwin || linux

package filestore

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Rule W's exclusive create (R109 amendment, 2026-12-03): a document with
// no base writes only by an exclusive create; anything at the path asks.
// Expect.Exclusive creates only if nothing is at the name, a link
// included, and commits by the kernel's exclusive rename alone.

func exclTop(t *testing.T) string {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return top
}

func exclWrite(l Local, name, text string) (Result, error) {
	return l.Replace(context.Background(), name, Expect{Absent: true, Exclusive: true}, sha256.Sum256([]byte(text)), []byte(text), Options{})
}

// exclLeft lists the names in dir other than want (a temporary file left).
func exclLeft(t *testing.T, dir string, want ...string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
next:
	for _, e := range es {
		for _, w := range want {
			if e.Name() == w {
				continue next
			}
		}
		out = append(out, e.Name())
	}
	return out
}

func TestExclusiveCreatesWhenNothingIsThere(t *testing.T) {
	top := exclTop(t)
	p := filepath.Join(top, "a.go")
	res, err := exclWrite(Local{}, p, "mine\n")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "mine\n" || res.How != Created {
		t.Fatalf("not created: %q %v", b, res.How)
	}
	if res.Now.Entry.IsZero() || res.Now.Entry.Name != "a.go" {
		t.Fatalf("no entry for the base: %+v", res.Now.Entry)
	}
	if !CreatesExclusively(Local{}) {
		t.Fatal("Local does not claim the capability")
	}
}

func TestExclusiveRefusesWhatIsThere(t *testing.T) {
	for _, c := range []struct {
		what string
		mk   func(t *testing.T, top, p string)
	}{
		{"a file", func(t *testing.T, top, p string) {
			if err := os.WriteFile(p, []byte("theirs\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"a link to a file", func(t *testing.T, top, p string) {
			if err := os.WriteFile(filepath.Join(top, "b.go"), []byte("theirs\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("b.go", p); err != nil {
				t.Fatal(err)
			}
		}},
		{"a link to nothing", func(t *testing.T, top, p string) {
			if err := os.Symlink("b.go", p); err != nil {
				t.Fatal(err)
			}
		}},
		{"a directory", func(t *testing.T, top, p string) {
			if err := os.Mkdir(p, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.what, func(t *testing.T) {
			top := exclTop(t)
			p := filepath.Join(top, "a.go")
			c.mk(t, top, p)
			_, err := exclWrite(Local{}, p, "mine\n")
			if !errors.Is(err, ErrOtherFile) {
				t.Fatalf("not refused as another file: %v", err)
			}
			if b, err := os.ReadFile(filepath.Join(top, "b.go")); err == nil && string(b) != "theirs\n" {
				t.Fatalf("the link's target was written: %q", b)
			}
			if _, err := os.Stat(filepath.Join(top, "b.go")); c.what == "a link to nothing" && err == nil {
				t.Fatal("the link was followed: its target was created")
			}
			if left := exclLeft(t, top, "a.go", "b.go"); len(left) != 0 {
				t.Fatalf("left behind: %v", left)
			}
		})
	}
}

// racerSys puts a file at the name inside the exclusive rename, after
// every look of ours: the kernel's exclusive rename is what refuses.
type racerSys struct {
	sys
	path  string
	raced atomic.Bool
}

func (r *racerSys) Renameat(dirfd int, from, to string, how renameHow) error {
	if !strings.HasPrefix(to, ".") && r.raced.CompareAndSwap(false, true) {
		if err := os.WriteFile(r.path, []byte("theirs\n"), 0o644); err != nil {
			return err
		}
	}
	return r.sys.Renameat(dirfd, from, to, how)
}

func TestExclusiveFileAppearsBeforeTheRename(t *testing.T) {
	top := exclTop(t)
	p := filepath.Join(top, "a.go")
	rs := &racerSys{sys: hostSys(), path: p}
	_, err := exclWrite(Local{sys: rs}, p, "mine\n")
	if !rs.raced.Load() {
		t.Fatal("premise: the rename was never reached")
	}
	if !errors.Is(err, ErrOtherFile) {
		t.Fatalf("not refused as another file: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "theirs\n" {
		t.Fatalf("the file that appeared was replaced: %q", b)
	}
	if left := exclLeft(t, top, "a.go"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// plainSys is a volume with no exclusive rename (as HFS+ or a share).
type plainSys struct{ sys }

func (p plainSys) Fstatfs(fd int) (volume, error) {
	v, err := p.sys.Fstatfs(fd)
	v.excl = false
	return v, err
}

func TestExclusiveRefusedOnAVolumeWithoutIt(t *testing.T) {
	top := exclTop(t)
	p := filepath.Join(top, "a.go")
	_, err := exclWrite(Local{sys: plainSys{hostSys()}}, p, "mine\n")
	if !errors.Is(err, ErrOtherFile) {
		t.Fatalf("a look-then-rename was not refused: %v", err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("created by a look and a rename")
	}
}

// A link in a folder on the way is followed, as every save does: the
// create goes into the folder the path names when it is resolved.
func TestExclusiveFollowsLinksInTheFolders(t *testing.T) {
	top := exclTop(t)
	if err := os.Mkdir(filepath.Join(top, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if _, err := exclWrite(Local{}, filepath.Join(top, "dir", "a.go"), "mine\n"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(top, "real", "a.go")); string(b) != "mine\n" {
		t.Fatalf("not created through the folder link: %q", b)
	}
}

// An exclusive create whose folders are gone makes them (a save into a
// new folder), and creates in the last one.
func TestExclusiveMakesMissingFolders(t *testing.T) {
	top := exclTop(t)
	p := filepath.Join(top, "x", "y", "a.go")
	if _, err := exclWrite(Local{}, p, "mine\n"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "mine\n" {
		t.Fatalf("not created: %q", b)
	}
}

// swapSys swaps the first folder the save makes for a link to elsewhere,
// right after making it: the create must not follow it.
type swapSys struct {
	sys
	top     string
	swapped atomic.Bool
}

func (w *swapSys) Mkdirat(dirfd int, name string, perm uint32) error {
	if err := w.sys.(mkdirer).Mkdirat(dirfd, name, perm); err != nil {
		return err
	}
	if w.swapped.CompareAndSwap(false, true) {
		made := filepath.Join(w.top, name)
		if err := os.Remove(made); err != nil {
			return err
		}
		return os.Symlink(filepath.Join(w.top, "elsewhere"), made)
	}
	return nil
}

func TestExclusiveNeverFollowsAFolderItMadeThatBecameALink(t *testing.T) {
	top := exclTop(t)
	if err := os.Mkdir(filepath.Join(top, "elsewhere"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := &swapSys{sys: hostSys(), top: top}
	_, err := exclWrite(Local{sys: w}, filepath.Join(top, "x", "a.go"), "mine\n")
	if !w.swapped.Load() {
		t.Fatal("premise: no folder was made")
	}
	if !errors.Is(err, ErrOtherFile) {
		t.Fatalf("not refused as another file: %v", err)
	}
	if left := exclLeft(t, filepath.Join(top, "elsewhere")); len(left) != 0 {
		t.Fatalf("created through the link: %v", left)
	}
}
