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

// Attack 1 & 5: ui.NewEmpty with default RootCanonical=false and standalone
// ui.OpenLoop (cmd/kgz) must still correct wrong-case, symlinked, and NFD roots.
func TestZZNeonFileidrootUnprovedRootsAndOpenLoop(t *testing.T) {
	base := t.TempDir()
	realBase, err := comments.Canonical(base)
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(realBase, "Proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.go", filepath.Join(proj, "rel.go")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(proj, "a.go"), filepath.Join(proj, "abs.go")); err != nil {
		t.Fatal(err)
	}
	via := filepath.Join(realBase, "via")
	if err := os.Symlink(proj, via); err != nil {
		t.Fatal(err)
	}

	checkNewEmpty := func(t *testing.T, label, root string) {
		t.Helper()
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle})
		w, err := NewEmpty(Config{
			Root:   root,
			Font:   testFont(),
			Book:   book,
			Marks:  reviewdoc.NewMemStore(),
			Port:   agent,
			Strict: true,
		})
		if err != nil {
			book.Close()
			t.Fatalf("%s: NewEmpty: %v", label, err)
		}
		t.Cleanup(func() { w.Close(); book.Close() })
		for _, p := range []string{"a.go", "rel.go", "abs.go"} {
			got, err := w.rel(p)
			if err != nil || got != "a.go" {
				t.Errorf("%s: w.rel(%q) = %q, %v; want a.go, nil", label, p, got, err)
			}
		}
	}

	t.Run("symlink_root", func(t *testing.T) {
		checkNewEmpty(t, "symlink_root", via)
	})
	if _, err := os.Stat(filepath.Join(realBase, "proj")); err == nil {
		t.Run("wrong_case_root", func(t *testing.T) {
			checkNewEmpty(t, "wrong_case_root", filepath.Join(realBase, "proj"))
		})
	}
	t.Run("nfd_root", func(t *testing.T) {
		nfc, nfd := "caf\u00e9", "cafe\u0301"
		dir := filepath.Join(realBase, nfc)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(realBase, nfd)); err != nil {
			t.Skip("volume does not fold NFC/NFD")
		}
		diskRoot, err := comments.Canonical(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(diskRoot, "a.go"), []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("a.go", filepath.Join(diskRoot, "rel.go")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(diskRoot, "a.go"), filepath.Join(diskRoot, "abs.go")); err != nil {
			t.Fatal(err)
		}
		other := nfd
		if filepath.Base(diskRoot) == nfd {
			other = nfc
		}
		checkNewEmpty(t, "nfd_root", filepath.Join(realBase, other))
	})

	// Standalone cmd/kgz path (ui.OpenLoop) must remain unchanged.
	t.Run("openloop_symlink_root", func(t *testing.T) {
		state := filepath.Join(t.TempDir(), "state")
		l, err := OpenLoop(LoopOptions{
			Root:        via,
			StateDir:    state,
			Open:        "a.go",
			Font:        testFont(),
			ManualAgent: true,
			Strict:      true,
		})
		if err != nil {
			t.Fatalf("OpenLoop: %v", err)
		}
		t.Cleanup(func() { l.Close() })
		for _, p := range []string{"a.go", "rel.go", "abs.go"} {
			got, err := l.W.ids.Name(p)
			if err != nil || got != "a.go" {
				t.Errorf("OpenLoop w.ids.Name(%q) = %q, %v; want a.go, nil", p, got, err)
			}
		}
	})
}
