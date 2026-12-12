package testrig

import (
	"os"
	"path/filepath"
	"testing"
)

// Scenario paths never leave their directory: not by "..", an absolute path,
// or a symbolic link (R57: a scenario may come from an untrusted reviewer).
func TestInsideRefusesEscapes(t *testing.T) {
	root := t.TempDir()
	out := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, l := range []struct{ name, target string }{
		{"out", out},                           // a directory outside
		{"d/up", ".."},                         // relative, to root itself: allowed below
		{"gone", filepath.Join(out, "nofile")}, // dangling
		{"ok", "d"},
	} {
		if err := os.Symlink(l.target, filepath.Join(root, l.name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"", "../x", "a/../../x", "/etc/passwd", "../../" + out + "/x", "out/x", "out", "gone", "d/up/out/x"} {
		if p, err := inside(root, bad); err == nil {
			t.Errorf("inside(%q) = %q, want refused", bad, p)
		}
	}
	for _, good := range []string{"a.txt", "d/new/f.go", "ok/f.go", "d/up/a.txt"} {
		if p, err := inside(root, good); err != nil || p != filepath.Join(root, filepath.FromSlash(good)) {
			t.Errorf("inside(%q) = %q, %v; want it under root", good, p, err)
		}
	}
}

func TestParseRefusesSectionsOutside(t *testing.T) {
	for _, name := range []string{"../x", "/tmp/x", "a/../../x"} {
		if _, err := ParseText("x.txt", "editor a.txt\n-- a.txt --\nx\n-- "+name+" --\ny\n"); err == nil {
			t.Errorf("section %q parsed", name)
		}
	}
}
