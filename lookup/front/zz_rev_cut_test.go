package front

import (
	"os"
	"path/filepath"
	"testing"
)

// rev-cut, R49b floor: "Go files that are gitignored or over the size
// limit are not fed to gopls" is said once per answer *when such files
// exist*. Unfed is counted only at the folder's load, so a file that
// becomes unfed after the load (created gitignored by go generate, or a
// tracked file newly matched by .gitignore) is read by gopls (at the load,
// or when the snapshot diff reports it deleted, which gopls answers by
// re-reading the file), never fed again, and never counted: every later
// answer is silent about it until gopls restarts.

func TestZZRevCutIgnoredFileCreatedAfterLoadNotCounted(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	write(t, filepath.Join(root, ".gitignore"), "gen.go\n")
	h := newHooked(t, fk.options())
	if ans := h.answer(t, atCall(root)); ans.Unfed != 0 {
		t.Fatalf("fixture: Unfed %d before gen.go exists", ans.Unfed)
	}
	write(t, filepath.Join(root, "gen.go"), "package a\n\nvar G = Hello()\n")
	if ans := h.answer(t, atCall(root)); ans.Unfed < 1 {
		t.Fatalf("gitignored gen.go now exists and is never fed to gopls, yet the answer counts no unfed file (Unfed %d)", ans.Unfed)
	}
}

func TestZZRevCutTrackedFileIgnoredAfterLoadNotCounted(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	b := filepath.Join(root, "b.go")
	write(t, b, "package a\n\nvar B = Hello()\n")
	h := newHooked(t, fk.options())
	if ans := h.answer(t, atCall(root)); ans.Unfed != 0 {
		t.Fatalf("fixture: Unfed %d", ans.Unfed)
	}
	write(t, filepath.Join(root, ".gitignore"), "b.go\n")
	h.answer(t, atCall(root)) // the diff reports b.go deleted; gopls re-reads it
	write(t, b, "package a\n\nvar B = Hello()\nvar C = Hello()\n")
	if ans := h.answer(t, atCall(root)); ans.Unfed < 1 {
		t.Fatalf("b.go is now gitignored (exists, gopls loads it, edits not fed), yet Unfed %d", ans.Unfed)
	}
}

// SMALL: gopls (go/build) loads a symlinked .go file in a package
// directory; the snapshot never holds symlinks, so its edits are never fed,
// and the unfed walk counts regular files only: nothing is said.
func TestZZRevCutSymlinkedGoFileNotCounted(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	outside := realTemp(t)
	write(t, filepath.Join(outside, "s.go"), "package a\n\nvar S = Hello()\n")
	if err := os.Symlink(filepath.Join(outside, "s.go"), filepath.Join(root, "s.go")); err != nil {
		t.Fatal(err)
	}
	h := newHooked(t, fk.options())
	if ans := h.answer(t, atCall(root)); ans.Unfed < 1 {
		t.Fatalf("symlinked s.go is loaded by gopls and never fed, yet Unfed %d", ans.Unfed)
	}
}
