package fileid

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// caseInsensitive reports whether dir's volume folds case.
func caseInsensitive(t *testing.T, dir string) bool {
	p := filepath.Join(dir, "probe-a")
	write(t, p, "")
	defer os.Remove(p)
	_, err := os.Stat(filepath.Join(dir, "PROBE-A"))
	return err == nil
}

func name(t *testing.T, n *Names, p string) string {
	t.Helper()
	s, err := n.Name(p)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return s
}

func TestSpellingsOfOneFileAreOneName(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "Dir", "c.go"), "x")
	n := New(root)
	if got := name(t, n, "Dir/c.go"); got != "Dir/c.go" {
		t.Fatalf("exact spelling: %q", got)
	}
	if caseInsensitive(t, root) {
		for _, p := range []string{"dir/C.go", "DIR/c.GO", filepath.Join(root, "dir", "C.go")} {
			if got := name(t, n, p); got != "Dir/c.go" {
				t.Errorf("%s: %q, want Dir/c.go", p, got)
			}
		}
		// twice: the remembered answer is the same
		if got := name(t, n, "dir/C.go"); got != "Dir/c.go" {
			t.Errorf("again: %q", got)
		}
	} else if got := name(t, n, "dir/C.go"); got != "dir/C.go" {
		t.Errorf("case-sensitive volume, missing file keeps its spelling: %q", got)
	}
	// NFD and NFC of "é" are one file where the volume says so
	nfc, nfd := "é.go", "é.go"
	write(t, filepath.Join(root, nfc), "y")
	if _, err := os.Stat(filepath.Join(root, nfd)); err == nil {
		if got := name(t, n, nfd); got != nfc {
			t.Errorf("NFD spelling: %q, want the NFC entry", got)
		}
	}
}

func TestSymlinksAndNewFiles(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.go"), "a")
	write(t, filepath.Join(root, "b.go"), "b")
	if err := os.Symlink("a.go", filepath.Join(root, "l.go")); err != nil {
		t.Skip(err)
	}
	n := New(root)
	if got := name(t, n, "l.go"); got != "a.go" {
		t.Fatalf("symlink: %q", got)
	}
	// retargeted: the remembered answer is checked, not trusted
	os.Remove(filepath.Join(root, "l.go"))
	if err := os.Symlink("b.go", filepath.Join(root, "l.go")); err != nil {
		t.Fatal(err)
	}
	if got := name(t, n, "l.go"); got != "b.go" {
		t.Fatalf("retargeted symlink: %q", got)
	}
	// a link out of the workspace keeps its own name
	out := filepath.Join(t.TempDir(), "o.go")
	write(t, out, "o")
	if err := os.Symlink(out, filepath.Join(root, "o.go")); err != nil {
		t.Fatal(err)
	}
	if got := name(t, n, "o.go"); got != "o.go" {
		t.Fatalf("link outside: %q", got)
	}
	if got := name(t, n, "new/x.go"); got != "new/x.go" {
		t.Fatalf("new file: %q", got)
	}
	if _, err := n.Name("../x.go"); err == nil {
		t.Fatal("outside accepted")
	}
	if _, err := n.Name(root); err == nil {
		t.Fatal("the root itself accepted")
	}
}

func TestRootThatIsALink(t *testing.T) {
	real := t.TempDir()
	write(t, filepath.Join(real, "a.go"), "a")
	link := filepath.Join(t.TempDir(), "ws")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	n := New(link)
	if got := name(t, n, filepath.Join(link, "a.go")); got != "a.go" {
		t.Fatalf("%q", got)
	}
}
