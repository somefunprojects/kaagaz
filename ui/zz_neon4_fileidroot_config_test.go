package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Attack 1 & 2: Config's zero value keeps RootCanonical=false; ui.New still
// resolves symlinked/wrong-case roots by default; Remote=true skips fileid even
// if RootCanonical=true; RootCanonical=true with Canonical(via)+"/" matches
// default NewEmpty(via).
func TestZZNeon4FileidrootConfigDefaultsAndRemote(t *testing.T) {
	var zero Config
	if zero.RootCanonical {
		t.Fatal("zero Config has RootCanonical=true, want false")
	}

	base := t.TempDir()
	realBase, err := comments.Canonical(base)
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(realBase, "Proj")
	if err := os.MkdirAll(filepath.Join(proj, "Dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "Dir", "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("Dir", "a.go"), filepath.Join(proj, "rel.go")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(proj, "Dir", "a.go"), filepath.Join(proj, "abs.go")); err != nil {
		t.Fatal(err)
	}
	via := filepath.Join(realBase, "via")
	if err := os.Symlink(proj, via); err != nil {
		t.Fatal(err)
	}

	newBook := func(t *testing.T) (*comments.Book, agentport.Port) {
		t.Helper()
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { book.Close() })
		ag := fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle})
		return book, ag
	}

	t.Run("ui_New_default_spells_symlink_root", func(t *testing.T) {
		book, ag := newBook(t)
		w, err := New(Config{
			Root:   via,
			Font:   testFont(),
			Book:   book,
			Marks:  reviewdoc.NewMemStore(),
			Port:   ag,
			Strict: true,
		}, "Dir/a.go")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(func() { w.Close() })
		for _, p := range []string{"Dir/a.go", "rel.go", "abs.go"} {
			got, err := w.rel(p)
			if err != nil || got != "Dir/a.go" {
				t.Errorf("w.rel(%q) = %q, %v; want Dir/a.go, nil", p, got, err)
			}
		}
	})

	t.Run("remote_ignores_RootCanonical", func(t *testing.T) {
		book, ag := newBook(t)
		w, err := NewEmpty(Config{
			Root:          "/remote/workspace",
			RootCanonical: true,
			Remote:        true,
			Font:          testFont(),
			Book:          book,
			Marks:         reviewdoc.NewMemStore(),
			Port:          ag,
			Strict:        true,
		})
		if err != nil {
			t.Fatalf("NewEmpty remote: %v", err)
		}
		t.Cleanup(func() { w.Close() })
		if w.ids != nil {
			t.Fatalf("remote workspace has non-nil w.ids")
		}
	})

	t.Run("RootCanonical_trailing_slash_parity", func(t *testing.T) {
		canon, err := comments.Canonical(via)
		if err != nil {
			t.Fatal(err)
		}
		book1, ag1 := newBook(t)
		wNew, err := NewEmpty(Config{
			Root:   via,
			Font:   testFont(),
			Book:   book1,
			Marks:  reviewdoc.NewMemStore(),
			Port:   ag1,
			Strict: true,
		})
		if err != nil {
			t.Fatalf("NewEmpty(via): %v", err)
		}
		t.Cleanup(func() { wNew.Close() })

		book2, ag2 := newBook(t)
		wCan, err := NewEmpty(Config{
			Root:          canon + string(filepath.Separator),
			RootCanonical: true,
			Font:          testFont(),
			Book:          book2,
			Marks:         reviewdoc.NewMemStore(),
			Port:          ag2,
			Strict:        true,
		})
		if err != nil {
			t.Fatalf("NewEmpty(canon+/): %v", err)
		}
		t.Cleanup(func() { wCan.Close() })

		paths := []string{"Dir/a.go", "rel.go", "abs.go", "Dir/missing.go"}
		if _, err := os.Stat(filepath.Join(proj, "dir", "A.go")); err == nil {
			paths = append(paths, "dir/A.go")
		}
		for _, p := range paths {
			a, errA := wNew.rel(p)
			b, errB := wCan.rel(p)
			if errA != nil || errB != nil || a != b {
				t.Errorf("rel(%q): New=(%q,%v) Canonical=(%q,%v)", p, a, errA, b, errB)
			}
		}
	})
}
