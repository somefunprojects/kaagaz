//go:build darwin || linux

package filestore

// After review 5 of the save path (DECISIONS 32): a step acts on the file
// it proved something about, a clean exit moves a young file, the poll
// says when a holder lets go, and kept files of a place that is gone are
// collected. Real disk, layer A of R30; the other program is a descriptor
// of this process.

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The unlink is of a file, not of a name: when the name holds another
// file than the one the caller proved something about, that file stays,
// under that name, and the call says so.
func TestUnlinkatRemovesOnlyTheFileItWasGiven(t *testing.T) {
	dir := t.TempDir()
	s := hostSys()
	D, err := s.OpenDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(D)
	for _, name := range []string{
		".dtsave-0123456789abcdef-01d09d19c2139a46aebfb577780d123d-fcbc800db3f1867000b852f1ce0044b8-0000beef-c",
		"plain",
	} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte("proved redundant\n"), 0o644)
		proved, err := s.Fstatat(D, name)
		if err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(dir, "other")
		os.WriteFile(other, []byte("bytes nobody was shown\n"), 0o644)
		if err := os.Rename(other, p); err != nil { // another program's file arrives under the name
			t.Fatal(err)
		}
		if err := s.Unlinkat(D, name, proved); !errors.Is(err, syscall.ESTALE) {
			t.Errorf("%s: unlink of a name that holds another file: %v, want ESTALE", name, err)
		}
		if b, _ := os.ReadFile(p); string(b) != "bytes nobody was shown\n" {
			t.Errorf("%s: the name holds %q after an unlink that was meant for another file", name, b)
		}
		if es, _ := os.ReadDir(dir); len(es) != 1 {
			t.Errorf("%s: the directory holds %v", name, es)
		}
		now, _ := s.Fstatat(D, name)
		if err := s.Unlinkat(D, name, now); err != nil {
			t.Errorf("%s: unlink of the file the name holds: %v", name, err)
		}
		if es, _ := os.ReadDir(dir); len(es) != 0 {
			t.Errorf("%s: left %v", name, es)
		}
	}
}

// The name asked for is the name used, whatever the file under it is
// called a moment later; another spelling of the same name is still told.
func TestSpellingIsOfTheNameAskedFor(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "Read Me.txt"), []byte("x"), 0o644)
	s := hostSys()
	D, err := s.OpenDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(D)
	if _, err := os.Stat(filepath.Join(dir, "read me.TXT")); err == nil { // a volume that ignores case
		if got := s.Spelling(D, "read me.TXT"); got != "Read Me.txt" {
			t.Errorf("spelling of read me.TXT: %q", got)
		}
	}
	if got := s.Spelling(D, "Read Me.txt"); got != "Read Me.txt" {
		t.Errorf("spelling: %q", got)
	}
}
