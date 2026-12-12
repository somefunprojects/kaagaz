package fileid

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Attack 2: trailing slashes, /., and redundant separators on a canonical root
// must clean identically in NewCanonical and New, with zero ancestor listings.
func TestZZNeon4FileidrootTrailingSlashAndCleanParity(t *testing.T) {
	base := t.TempDir()
	realBase := New(base).real
	if realBase == "" {
		t.Fatal("New found no real spelling for TempDir")
	}
	proj := filepath.Join(realBase, "Proj")
	write(t, filepath.Join(proj, "Dir", "a.go"), "package a\n")
	if err := os.Symlink(filepath.Join("Dir", "a.go"), filepath.Join(proj, "rel.go")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(proj, "Dir", "a.go"), filepath.Join(proj, "abs.go")); err != nil {
		t.Fatal(err)
	}

	ref := New(proj)
	variants := []struct {
		name string
		root string
	}{
		{"trailing_slash", proj + string(filepath.Separator)},
		{"dot_suffix", proj + string(filepath.Separator) + "."},
		{"double_sep", strings.Replace(proj, string(filepath.Separator), string(filepath.Separator)+string(filepath.Separator), 1)},
	}
	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			var listed []string
			old := readDir
			readDir = func(d string) ([]os.DirEntry, error) { listed = append(listed, d); return old(d) }
			c := NewCanonical(tc.root)
			readDir = old

			if len(listed) != 0 {
				t.Fatalf("NewCanonical(%q) listed %v, want none", tc.root, listed)
			}
			if c.root != ref.root || c.real != ref.real || c.folds != ref.folds {
				t.Fatalf("NewCanonical(%q) = {root:%q real:%q folds:%v}, want {root:%q real:%q folds:%v}",
					tc.root, c.root, c.real, c.folds, ref.root, ref.real, ref.folds)
			}
			paths := []string{"Dir/a.go", "rel.go", "abs.go", "Dir/missing.go"}
			if ref.folds {
				paths = append(paths, "dir/A.go")
			}
			for _, p := range paths {
				if a, b := name(t, ref, p), name(t, c, p); a != b {
					t.Errorf("Name(%q): New=%q NewCanonical=%q", p, a, b)
				}
			}
			en, okn := ref.EntryOf(filepath.Join(proj, "rel.go"))
			ec, okc := c.EntryOf(filepath.Join(proj, "rel.go"))
			if !okn || !okc || en != ec {
				t.Errorf("EntryOf(rel.go): New=(%+v,%v) NewCanonical=(%+v,%v)", en, okn, ec, okc)
			}
		})
	}
}

// Attack 3 & 4: NewCanonical must match New on (a) an absolute symlink inside
// the workspace whose target spells the root in another case, (b) a same-tick
// case-only rename of a subdirectory inside the workspace (including Lands),
// and (c) missing / broken-symlink roots returning empty real without listing.
func TestZZNeon4FileidrootAbsSymlinkWrongCaseRootAndSubdirSameTick(t *testing.T) {
	t.Run("abs_symlink_with_wrong_case_root", func(t *testing.T) {
		base := t.TempDir()
		realBase := New(base).real
		proj := filepath.Join(realBase, "Proj")
		write(t, filepath.Join(proj, "sub", "a.go"), "package a\n")
		if !caseInsensitive(t, realBase) {
			t.Skip("case-sensitive volume")
		}
		wrongTarget := filepath.Join(realBase, "proj", "sub", "a.go")
		if err := os.Symlink(wrongTarget, filepath.Join(proj, "wrongcase_abs.go")); err != nil {
			t.Skip(err)
		}
		n := New(proj)
		c := NewCanonical(proj)
		gotN := name(t, n, "wrongcase_abs.go")
		gotC := name(t, c, "wrongcase_abs.go")
		if gotN != "sub/a.go" || gotC != gotN {
			t.Fatalf("Name(wrongcase_abs.go): New=%q NewCanonical=%q, want sub/a.go", gotN, gotC)
		}
	})

	t.Run("subdir_same_tick_case_rename", func(t *testing.T) {
		base := t.TempDir()
		real := New(base).real
		write(t, filepath.Join(real, "dir", "a.go"), "x\n")
		c := NewCanonical(real)
		if !c.folds {
			t.Skip("case-sensitive volume")
		}
		if got := name(t, c, "dir/a.go"); got != "dir/a.go" {
			t.Fatalf("initial Name(dir/a.go) = %q, want dir/a.go", got)
		}
		di, err := os.Stat(real)
		if err != nil {
			t.Fatal(err)
		}
		before := di.ModTime()
		if err := os.Rename(filepath.Join(real, "dir"), filepath.Join(real, "Dir")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(real, before, before); err != nil {
			t.Fatal(err)
		}
		if got := name(t, c, "dir/a.go"); got != "Dir/a.go" {
			t.Fatalf("Name(dir/a.go) after same-tick subdir rename = %q, want Dir/a.go", got)
		}
		if got := name(t, c, "Dir/a.go"); got != "Dir/a.go" {
			t.Fatalf("Name(Dir/a.go) after same-tick subdir rename = %q, want Dir/a.go", got)
		}
		if err := os.Remove(filepath.Join(real, "Dir", "a.go")); err != nil {
			t.Fatal(err)
		}
		e, ok := c.Lands(filepath.Join(real, "dir", "a.go"))
		if !ok || e.Real != filepath.Join(real, "Dir", "a.go") {
			t.Fatalf("Lands(dir/a.go) = (%+v, %v), want Real=%q", e, ok, filepath.Join(real, "Dir", "a.go"))
		}
	})

	t.Run("missing_and_broken_symlink_root", func(t *testing.T) {
		base := t.TempDir()
		realBase := New(base).real
		missing := filepath.Join(realBase, "does-not-exist")
		broken := filepath.Join(realBase, "broken-link")
		if err := os.Symlink(missing, broken); err != nil {
			t.Skip(err)
		}
		for _, root := range []string{missing, broken} {
			var listed []string
			old := readDir
			readDir = func(d string) ([]os.DirEntry, error) { listed = append(listed, d); return old(d) }
			c := NewCanonical(root)
			readDir = old
			if len(listed) != 0 {
				t.Errorf("NewCanonical(%q) listed %v, want none", root, listed)
			}
			n := New(root)
			if c.real != "" || n.real != "" {
				t.Errorf("root %q: New.real=%q NewCanonical.real=%q, want both empty", root, n.real, c.real)
			}
		}
	})
}
