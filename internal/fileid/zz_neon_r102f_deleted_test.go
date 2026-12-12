package fileid

import (
	"os"
	"path/filepath"
	"testing"
)

// When a symlink is deleted and Name is called on it again, memo[lex] is
// deleted, but fold[strings.ToLower(lex)] is left behind. On a case-folding
// volume, Known continues to report the deleted link as naming its old target.
func TestZZNeonR102FDeletedLinkStaysInFoldMap(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "real.go"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.go")
	if err := os.Symlink("real.go", link); err != nil {
		t.Skip(err)
	}
	n := New(root)
	if !n.folds {
		t.Skip("case-sensitive volume")
	}
	got, err := n.Name("link.go")
	if err != nil || got != "real.go" {
		t.Fatalf("Name(link.go) = %q, %v; want real.go", got, err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	got, err = n.Name("link.go")
	if err != nil {
		t.Fatalf("Name(deleted link.go) err = %v", err)
	}
	if got != "link.go" {
		t.Fatalf("Name(deleted link.go) = %q, want link.go", got)
	}
	if k, ok := n.Known("link.go"); ok {
		t.Fatalf("Known(deleted link.go) = %q, true; want \"\", false (stale fold entry)", k)
	}
}
