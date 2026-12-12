package fileid

import (
	"os"
	"path/filepath"
	"testing"
)

// same(a, b) when a != b only checks os.SameFile(stat(a), stat(b)) and never
// checks n.own(b). If b was once the file's own name (e.g. "dir/a.go" or
// "a.go") and is later replaced by a symlinked parent dir or renamed by case
// only, Name(a) keeps returning the stale non-own name b while Name(newOwn)
// returns the real name: two names for one file.
func TestZZNeon2R102IDSameSkipsOwnCheckForAlias(t *testing.T) {
	t.Run("symlink_to_replaced_dir", func(t *testing.T) {
		root := t.TempDir()
		write(t, filepath.Join(root, "dir", "a.go"), "same\n")
		write(t, filepath.Join(root, "other", "a.go"), "same\n")
		if err := os.Symlink(filepath.Join("dir", "a.go"), filepath.Join(root, "link.go")); err != nil {
			t.Skip(err)
		}
		n := New(root)
		if got := name(t, n, "link.go"); got != "dir/a.go" {
			t.Fatalf("initial Name(link.go) = %q, want dir/a.go", got)
		}
		if err := os.RemoveAll(filepath.Join(root, "dir")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("other", filepath.Join(root, "dir")); err != nil {
			t.Fatal(err)
		}
		if got := name(t, n, "other/a.go"); got != "other/a.go" {
			t.Fatalf("Name(other/a.go) = %q, want other/a.go", got)
		}
		if got := name(t, n, "link.go"); got != "other/a.go" {
			t.Fatalf("Name(link.go) after dir -> other = %q, want other/a.go", got)
		}
	})

	t.Run("case_only_rename_after_other_case", func(t *testing.T) {
		root := t.TempDir()
		write(t, filepath.Join(root, "a.go"), "x\n")
		n := New(root)
		if !n.folds {
			t.Skip("case-sensitive volume")
		}
		if got := name(t, n, "A.go"); got != "a.go" {
			t.Fatalf("initial Name(A.go) = %q, want a.go", got)
		}
		if err := os.Rename(filepath.Join(root, "a.go"), filepath.Join(root, "A.go")); err != nil {
			t.Fatal(err)
		}
		if got := name(t, n, "A.go"); got != "A.go" {
			t.Fatalf("Name(A.go) after rename = %q, want A.go (stale memo alias)", got)
		}
		if got := name(t, n, "a.go"); got != "A.go" {
			t.Fatalf("Name(a.go) after rename = %q, want A.go", got)
		}
	})
}

// listed caches directory spellings solely by directory ModTime. A case-only
// rename within the same mtime tick (e.g. coarse 1-second filesystem mtimes or
// preserved mtime) leaves n.spell stale, so Name("a.go") returns "a.go" while
// Name("A.go") returns "A.go": two names for one file.
func TestZZNeon2R102IDMtimeCacheStaleWithinTick(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.go"), "x\n")
	n := New(root)
	if !n.folds {
		t.Skip("case-sensitive volume")
	}
	// First call memoizes a.go -> a.go; second call exercises own() -> listed(),
	// populating n.spell[n.real] with the directory's current ModTime.
	if got := name(t, n, "a.go"); got != "a.go" {
		t.Fatalf("first Name(a.go) = %q, want a.go", got)
	}
	if got := name(t, n, "a.go"); got != "a.go" {
		t.Fatalf("second Name(a.go) = %q, want a.go", got)
	}
	di, err := os.Stat(n.real)
	if err != nil {
		t.Fatal(err)
	}
	before := di.ModTime()

	// Rename a.go -> A.go within the same mtime tick (coarse mtime).
	if err := os.Rename(filepath.Join(root, "a.go"), filepath.Join(root, "A.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(n.real, before, before); err != nil {
		t.Fatal(err)
	}

	if got := name(t, n, "A.go"); got != "A.go" {
		t.Fatalf("Name(A.go) = %q, want A.go", got)
	}
	if got := name(t, n, "a.go"); got != "A.go" {
		t.Fatalf("Name(a.go) after same-mtime-tick rename = %q, want A.go", got)
	}
}

// On a volume that normalizes NFC/NFD (macOS APFS), Known only folds via
// strings.ToLower and misses the NFD spelling of an open NFC file.
func TestZZNeon2R102IDKnownMissesNFDOnNormalizingVolume(t *testing.T) {
	root := t.TempDir()
	nfc, nfd := "\u00e9.go", "e\u0301.go"
	write(t, filepath.Join(root, nfc), "y\n")
	if _, err := os.Stat(filepath.Join(root, nfd)); err != nil {
		t.Skip("volume does not fold NFC/NFD")
	}
	n := New(root)
	if got := name(t, n, nfc); got != nfc {
		t.Fatalf("Name(NFC) = %q, want %q", got, nfc)
	}
	if got, ok := n.Known(nfd); !ok || got != nfc {
		t.Fatalf("Known(NFD %q) = %q, %v; want %q, true", nfd, got, ok, nfc)
	}
}
