package gitobj

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRepackMidLoad verifies that a Store opened before git repacks loose
// objects (auto-gc on, repack forced mid-load) still reads and reports Has
// for objects that were loose when the Store first scanned pack/.
func TestRepackMidLoad(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	git(t, dir, nil, "init", "-q", "-b", "main")
	// Leave auto-gc explicitly enabled (low thresholds so gc --auto acts).
	git(t, dir, nil, "config", "gc.auto", "1")
	git(t, dir, nil, "config", "gc.autoDetach", "false")

	for i := range 5 {
		name := fmt.Sprintf("f%d.txt", i)
		os.WriteFile(filepath.Join(dir, name), []byte(fmt.Sprintf("content %d\n", i)), 0o644)
	}
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c1")

	b0 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f0.txt")))
	b1 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f1.txt")))
	want1 := git(t, dir, nil, "cat-file", "blob", b1)

	// Open the store and perform one read so st.packs is initialized while
	// objects are still loose.
	s := OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	defer s.Close()
	if typ, _, err := s.Read(b0); err != nil || typ != "blob" {
		t.Fatalf("initial read b0: %q %v", typ, err)
	}

	// Force a repack mid-load (auto-gc on; repack -a -d packs and deletes loose).
	git(t, dir, nil, "repack", "-q", "-a", "-d")
	git(t, dir, nil, "prune-packed")
	if _, err := os.Stat(filepath.Join(dir, ".git", "objects", b1[:2], b1[2:])); err == nil {
		t.Fatal("fixture: b1 is still loose after repack")
	}

	// Object exists in the new pack; neither Has nor Read may report it missing.
	if !s.Has(b1) {
		t.Errorf("Store.Has(%s) = false after mid-load repack, want true", b1)
	}
	typ, got, err := s.Read(b1)
	if err != nil || typ != "blob" || !bytes.Equal(got, want1) {
		t.Fatalf("Store.Read(%s) after mid-load repack = (%q, %d bytes, %v), want blob %d bytes", b1, typ, len(got), err, len(want1))
	}
}
