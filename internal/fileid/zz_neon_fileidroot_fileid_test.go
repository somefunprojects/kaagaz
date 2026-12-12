package fileid

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Attack 1: fileid.New must still correct a root passed with wrong case (APFS),
// via a symlink, or with NFD spelling, and match NewCanonical on the canonical
// spelling while NewCanonical lists zero ancestors.
func TestZZNeonFileidrootNewStillCorrectsUnprovedRoots(t *testing.T) {
	base := t.TempDir()
	realBase := New(base).real
	if realBase == "" {
		t.Fatal("New found no real spelling for TempDir")
	}

	// Wrong-case root on case-insensitive volume + symlinked root.
	projReal := filepath.Join(realBase, "Proj")
	write(t, filepath.Join(projReal, "Dir", "a.go"), "package a\n")
	if err := os.Symlink(filepath.Join("Dir", "a.go"), filepath.Join(projReal, "rel.go")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(projReal, "Dir", "a.go"), filepath.Join(projReal, "abs.go")); err != nil {
		t.Fatal(err)
	}
	via := filepath.Join(realBase, "via")
	if err := os.Symlink(projReal, via); err != nil {
		t.Fatal(err)
	}

	checkParity := func(t *testing.T, label, unprovedRoot, wantReal string) {
		t.Helper()
		n := New(unprovedRoot)
		if n.real != wantReal {
			t.Fatalf("%s: New(%q).real = %q, want %q", label, unprovedRoot, n.real, wantReal)
		}
		var listed []string
		old := readDir
		readDir = func(d string) ([]os.DirEntry, error) { listed = append(listed, d); return old(d) }
		c := NewCanonical(wantReal)
		readDir = old
		if len(listed) != 0 {
			t.Fatalf("%s: NewCanonical listed %v, want none", label, listed)
		}
		if c.real != wantReal {
			t.Fatalf("%s: NewCanonical(%q).real = %q, want %q", label, wantReal, c.real, wantReal)
		}

		// Verify Name, Batch.Name, EntryOf, Text parity and zero ancestor listings in NewCanonical.
		paths := []string{"Dir/a.go", "rel.go", "abs.go", "Dir/missing.go"}
		if n.folds {
			paths = append(paths, "dir/A.go")
		}
		for _, p := range paths {
			gotN := name(t, n, p)
			listed = nil
			readDir = func(d string) ([]os.DirEntry, error) { listed = append(listed, d); return old(d) }
			gotC := name(t, c, p)
			readDir = old
			if gotN != gotC {
				t.Errorf("%s: Name(%q): New=%q NewCanonical=%q", label, p, gotN, gotC)
			}
			for _, d := range listed {
				if d != wantReal && !strings.HasPrefix(d, wantReal+string(filepath.Separator)) {
					t.Errorf("%s: NewCanonical.Name(%q) listed ancestor %q outside %q", label, p, d, wantReal)
				}
			}
		}
		if got := name(t, n, "rel.go"); got != "Dir/a.go" {
			t.Errorf("%s: Name(rel.go) = %q, want Dir/a.go", label, got)
		}
		if got := name(t, n, "abs.go"); got != "Dir/a.go" {
			t.Errorf("%s: Name(abs.go) = %q, want Dir/a.go", label, got)
		}
		if got, ok := n.Text(filepath.Join(wantReal, "Dir", "a.go")); !ok || got != "Dir/a.go" {
			t.Errorf("%s: Text(real/Dir/a.go) = %q, %v; want Dir/a.go, true", label, got, ok)
		}
		bn, bc := n.Batch(), c.Batch()
		for _, p := range paths {
			an, err := bn.Name(p)
			if err != nil {
				t.Fatalf("%s: Batch.Name(%q) on New: %v", label, p, err)
			}
			listed = nil
			readDir = func(d string) ([]os.DirEntry, error) { listed = append(listed, d); return old(d) }
			ac, err := bc.Name(p)
			readDir = old
			if err != nil {
				t.Fatalf("%s: Batch.Name(%q) on NewCanonical: %v", label, p, err)
			}
			if an != ac {
				t.Errorf("%s: Batch.Name(%q): New=%q NewCanonical=%q", label, p, an, ac)
			}
			for _, d := range listed {
				if d != wantReal && !strings.HasPrefix(d, wantReal+string(filepath.Separator)) {
					t.Errorf("%s: NewCanonical.Batch.Name(%q) listed ancestor %q outside %q", label, p, d, wantReal)
				}
			}
		}
		en, okn := n.EntryOf(filepath.Join(unprovedRoot, "rel.go"))
		ec, okc := c.EntryOf(filepath.Join(wantReal, "rel.go"))
		if !okn || !okc || en != ec {
			t.Errorf("%s: EntryOf(rel.go): New=(%+v,%v) NewCanonical=(%+v,%v)", label, en, okn, ec, okc)
		}
	}

	t.Run("symlink_root", func(t *testing.T) {
		checkParity(t, "symlink_root", via, projReal)
	})
	t.Run("tempdir_symlink_and_via", func(t *testing.T) {
		checkParity(t, "tempdir_via", filepath.Join(base, "via"), projReal)
	})
	if caseInsensitive(t, realBase) {
		t.Run("wrong_case_root", func(t *testing.T) {
			checkParity(t, "wrong_case_root", filepath.Join(realBase, "proj"), projReal)
		})
	}

	// NFD vs NFC root spelling on volumes that normalize Unicode (APFS).
	t.Run("nfd_root", func(t *testing.T) {
		nfc, nfd := "caf\u00e9", "cafe\u0301"
		dir := filepath.Join(realBase, nfc)
		write(t, filepath.Join(dir, "Dir", "a.go"), "package a\n")
		if _, err := os.Stat(filepath.Join(realBase, nfd)); err != nil {
			t.Skip("volume does not fold NFC/NFD")
		}
		// Find the spelling the directory actually holds (APFS keeps creation form; HFS+ forces NFD).
		ents, err := os.ReadDir(realBase)
		if err != nil {
			t.Fatal(err)
		}
		stored := ""
		for _, e := range ents {
			if e.Name() == nfc || e.Name() == nfd {
				stored = e.Name()
				break
			}
		}
		if stored == "" {
			t.Fatalf("neither NFC nor NFD found in %s", realBase)
		}
		other := nfd
		if stored == nfd {
			other = nfc
		}
		diskRoot := filepath.Join(realBase, stored)
		if err := os.Symlink(filepath.Join("Dir", "a.go"), filepath.Join(diskRoot, "rel.go")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(diskRoot, "Dir", "a.go"), filepath.Join(diskRoot, "abs.go")); err != nil {
			t.Fatal(err)
		}
		checkParity(t, "nfd_root", filepath.Join(realBase, other), diskRoot)
	})
}

// Attack 4: NewCanonical must still detect same-mtime-tick case-only renames,
// replaced-directory symlinks, and NFD Known inside the workspace (R108).
func TestZZNeonFileidrootNewCanonicalSameTickAndReplacedDir(t *testing.T) {
	t.Run("same_tick_case_rename", func(t *testing.T) {
		root := t.TempDir()
		real := New(root).real
		write(t, filepath.Join(real, "a.go"), "x\n")
		c := NewCanonical(real)
		if !c.folds {
			t.Skip("case-sensitive volume")
		}
		if got := name(t, c, "a.go"); got != "a.go" {
			t.Fatalf("first Name(a.go) = %q, want a.go", got)
		}
		di, err := os.Stat(real)
		if err != nil {
			t.Fatal(err)
		}
		before := di.ModTime()
		if err := os.Rename(filepath.Join(real, "a.go"), filepath.Join(real, "A.go")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(real, before, before); err != nil {
			t.Fatal(err)
		}
		if got := name(t, c, "A.go"); got != "A.go" {
			t.Fatalf("Name(A.go) = %q, want A.go", got)
		}
		if got := name(t, c, "a.go"); got != "A.go" {
			t.Fatalf("Name(a.go) after same-tick rename = %q, want A.go", got)
		}
	})

	t.Run("symlink_to_replaced_dir", func(t *testing.T) {
		root := t.TempDir()
		real := New(root).real
		write(t, filepath.Join(real, "dir", "a.go"), "same\n")
		write(t, filepath.Join(real, "other", "a.go"), "same\n")
		if err := os.Symlink(filepath.Join("dir", "a.go"), filepath.Join(real, "link.go")); err != nil {
			t.Skip(err)
		}
		c := NewCanonical(real)
		if got := name(t, c, "link.go"); got != "dir/a.go" {
			t.Fatalf("initial Name(link.go) = %q, want dir/a.go", got)
		}
		if err := os.RemoveAll(filepath.Join(real, "dir")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("other", filepath.Join(real, "dir")); err != nil {
			t.Fatal(err)
		}
		if got := name(t, c, "link.go"); got != "other/a.go" {
			t.Fatalf("Name(link.go) after dir -> other = %q, want other/a.go", got)
		}
	})

	t.Run("nfd_known", func(t *testing.T) {
		root := t.TempDir()
		real := New(root).real
		nfc, nfd := "\u00e9.go", "e\u0301.go"
		write(t, filepath.Join(real, nfc), "y\n")
		if _, err := os.Stat(filepath.Join(real, nfd)); err != nil {
			t.Skip("volume does not fold NFC/NFD")
		}
		c := NewCanonical(real)
		if got := name(t, c, nfc); got != nfc {
			t.Fatalf("Name(NFC) = %q, want %q", got, nfc)
		}
		if got, ok := c.Known(nfd); !ok || got != nfc {
			t.Fatalf("Known(NFD %q) = %q, %v; want %q, true", nfd, got, ok, nfc)
		}
	})
}
