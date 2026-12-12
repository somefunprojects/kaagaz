package fileid

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// NewCanonical lists none of the root's ancestors; New does. Names under
// either are the same, links and other cases included, and a rename of a
// name inside the workspace is seen at once by both (R108).
func TestNewCanonicalListsNoAncestor(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "dir", "a.go"), "x\n")
	if err := os.Symlink(filepath.Join("dir", "a.go"), filepath.Join(root, "link.go")); err != nil {
		t.Skip(err)
	}
	real := New(root).real
	if real == "" {
		t.Fatal("New found no spelling of the root")
	}
	var listed []string
	old := readDir
	readDir = func(d string) ([]os.DirEntry, error) { listed = append(listed, d); return old(d) }
	defer func() { readDir = old }()

	c := NewCanonical(real)
	for _, d := range listed {
		t.Errorf("NewCanonical listed %s", d)
	}
	listed = nil
	n := New(root)
	if runtime.GOOS == "darwin" {
		if len(listed) != 0 {
			t.Errorf("New listed %v on darwin (F_GETPATH avoids ancestor listings)", listed)
		}
	} else if len(listed) == 0 {
		t.Errorf("New listed nothing (the root's ancestors are its job)")
	}
	if n.real != c.real {
		t.Fatalf("real: New %q, NewCanonical %q", n.real, c.real)
	}
	for _, p := range []string{"dir/a.go", "link.go", "DIR/A.go", "dir/new.go"} {
		if p != strings.ToLower(p) && !n.folds {
			continue
		}
		if a, b := name(t, n, p), name(t, c, p); a != b {
			t.Errorf("Name(%s): New %q, NewCanonical %q", p, a, b)
		}
	}
	// a case-only rename inside the workspace: seen at the next Name
	if c.folds {
		if err := os.Rename(filepath.Join(real, "dir", "a.go"), filepath.Join(real, "dir", "A.go")); err != nil {
			t.Fatal(err)
		}
		if got := name(t, c, "dir/a.go"); got != "dir/A.go" {
			t.Errorf("after rename Name(dir/a.go) = %q, want dir/A.go", got)
		}
	}
}

// New still spells a root given through a symlink or in another case: only
// NewCanonical takes the root on trust.
func TestNewStillSpellsAnUnprovedRoot(t *testing.T) {
	base := t.TempDir()
	real := New(base).real
	write(t, filepath.Join(real, "Proj", "a.go"), "x\n")
	if err := os.Symlink(filepath.Join(real, "Proj"), filepath.Join(real, "via")); err != nil {
		t.Skip(err)
	}
	if got := New(filepath.Join(base, "via")).real; got != filepath.Join(real, "Proj") {
		t.Errorf("New(via link).real = %q, want %q", got, filepath.Join(real, "Proj"))
	}
	n := New(filepath.Join(real, "proj"))
	if n.folds {
		if n.real != filepath.Join(real, "Proj") {
			t.Errorf("New(other case).real = %q, want %q", n.real, filepath.Join(real, "Proj"))
		}
	}
}
