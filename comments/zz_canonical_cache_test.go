package comments

// Canonical's answer must follow the disk between two calls: a cache (or any
// other shortcut) must never hand back a spelling the disk no longer has.
// Every case compares Canonical with canonicalByListing, the algorithm as it
// was before any shortcut (Lstat, then the parent's full listing), and with
// the spelling the case expects.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// canonicalByListing is Canonical as first written: every component's
// spelling is read from its parent's full listing, nothing remembered.
func canonicalByListing(t testing.TB, dir string) string {
	t.Helper()
	abs, err := filepath.Abs(dir)
	ok(t, err)
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return abs
		}
		t.Fatal(err)
	}
	vol := filepath.VolumeName(real)
	rest := strings.TrimPrefix(real[len(vol):], string(filepath.Separator))
	out := vol + string(filepath.Separator)
	if rest == "" {
		return out
	}
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		out = filepath.Join(out, onDiskByListing(out, part))
	}
	return out
}

func onDiskByListing(parent, name string) string {
	want, err := os.Lstat(filepath.Join(parent, name))
	if err != nil {
		return name
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return name
	}
	for _, e := range entries {
		if e.Name() == name {
			return name
		}
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && os.SameFile(want, info) {
			return e.Name()
		}
	}
	return name
}

// canonTemp is a temp dir spelled as Canonical spells it, so expected
// values can be built by joining names onto it.
func canonTemp(t *testing.T) string {
	t.Helper()
	return canonicalByListing(t, t.TempDir())
}

func foldsCase(t *testing.T, dir string) bool {
	t.Helper()
	p := filepath.Join(dir, "FoldProbe")
	ok(t, os.Mkdir(p, 0o700))
	defer os.Remove(p)
	_, err := os.Stat(filepath.Join(dir, "foldprobe"))
	return err == nil
}

// checkCanon asserts Canonical(spell) == want and == the listing's answer.
func checkCanon(t *testing.T, step, spell, want string) {
	t.Helper()
	got, err := Canonical(spell)
	if err != nil {
		t.Fatalf("%s: Canonical(%q): %v", step, spell, err)
	}
	if ref := canonicalByListing(t, spell); got != ref {
		t.Errorf("%s: Canonical(%q) = %q, the listing says %q", step, spell, got, ref)
	}
	if want != "" && got != want {
		t.Errorf("%s: Canonical(%q) = %q, want %q", step, spell, got, want)
	}
}

func TestZZCanonCaseSpelledName(t *testing.T) {
	tmp := canonTemp(t)
	if !foldsCase(t, tmp) {
		t.Skip("volume is case-sensitive")
	}
	ok(t, os.MkdirAll(filepath.Join(tmp, "A.go", "sub"), 0o700))
	for i := 0; i < 3; i++ { // first call and remembered calls agree
		checkCanon(t, "a.go", filepath.Join(tmp, "a.go"), filepath.Join(tmp, "A.go"))
		checkCanon(t, "a.go/SUB", filepath.Join(tmp, "a.go", "SUB"), filepath.Join(tmp, "A.go", "sub"))
		checkCanon(t, "A.go", filepath.Join(tmp, "A.go"), filepath.Join(tmp, "A.go"))
	}
}

// A case-only rename of an ancestor between two calls, done at once and
// many times over (no sleep: a cache keyed by a coarse clock would miss it).
func TestZZCanonCaseRenamedAncestorBetweenCalls(t *testing.T) {
	tmp := canonTemp(t)
	if !foldsCase(t, tmp) {
		t.Skip("volume is case-sensitive")
	}
	names := []string{"Proj", "proj", "PROJ", "pRoj"}
	ok(t, os.MkdirAll(filepath.Join(tmp, names[0], "state"), 0o700))
	cur := names[0]
	for i := 0; i < 40; i++ {
		spell := filepath.Join(tmp, "proj", "state")
		checkCanon(t, "before rename "+cur, spell, filepath.Join(tmp, cur, "state"))
		next := names[(i+1)%len(names)]
		ok(t, os.Rename(filepath.Join(tmp, cur), filepath.Join(tmp, next)))
		cur = next
		checkCanon(t, "after rename to "+cur, spell, filepath.Join(tmp, cur, "state"))
	}
}

// A rename to another name, and a new directory under the old name.
func TestZZCanonRenamedAncestorReplaced(t *testing.T) {
	tmp := canonTemp(t)
	ok(t, os.MkdirAll(filepath.Join(tmp, "Work", "State"), 0o700))
	checkCanon(t, "first", filepath.Join(tmp, "Work", "State"), filepath.Join(tmp, "Work", "State"))
	ok(t, os.Rename(filepath.Join(tmp, "Work"), filepath.Join(tmp, "Moved")))
	checkCanon(t, "moved", filepath.Join(tmp, "Moved", "State"), filepath.Join(tmp, "Moved", "State"))
	ok(t, os.MkdirAll(filepath.Join(tmp, "work", "state"), 0o700))
	checkCanon(t, "new under old name", filepath.Join(tmp, "work", "state"), filepath.Join(tmp, "work", "state"))
	if foldsCase(t, tmp) {
		checkCanon(t, "old spelling", filepath.Join(tmp, "Work", "State"), filepath.Join(tmp, "work", "state"))
	}
}

// A symbolic link in the path, retargeted between calls.
func TestZZCanonSymlinkedAncestorRetargeted(t *testing.T) {
	tmp := canonTemp(t)
	ok(t, os.MkdirAll(filepath.Join(tmp, "One", "Inner"), 0o700))
	ok(t, os.MkdirAll(filepath.Join(tmp, "Two", "INNER"), 0o700))
	link := filepath.Join(tmp, "link")
	ok(t, os.Symlink(filepath.Join(tmp, "One"), link))
	fold := foldsCase(t, tmp)
	spell := filepath.Join(link, "Inner")
	if fold {
		spell = filepath.Join(link, "inner")
	}
	checkCanon(t, "to One", spell, filepath.Join(tmp, "One", "Inner"))
	ok(t, os.Remove(link))
	ok(t, os.Symlink(filepath.Join(tmp, "Two"), link))
	if fold {
		checkCanon(t, "to Two", spell, filepath.Join(tmp, "Two", "INNER"))
	} else {
		checkCanon(t, "to Two", filepath.Join(link, "INNER"), filepath.Join(tmp, "Two", "INNER"))
	}
	// A link swapped for the directory itself, at the same name.
	ok(t, os.Remove(link))
	ok(t, os.MkdirAll(filepath.Join(tmp, "link", "Inner"), 0o700))
	checkCanon(t, "link now a dir", filepath.Join(link, "Inner"), filepath.Join(tmp, "link", "Inner"))
}

const (
	nfc = "café"  // é as one code point
	nfd = "café" // e + combining acute
)

// NFC and NFD spellings of one name: on a volume that ignores the normal
// form the other spelling reaches the same entry and Canonical answers with
// the stored one, including after a rename that changes only the form.
func TestZZCanonUnicodeNormalForms(t *testing.T) {
	tmp := canonTemp(t)
	if !utf8.ValidString(nfc) {
		t.Fatal("bad constant")
	}
	ok(t, os.MkdirAll(filepath.Join(tmp, nfc, "s"), 0o700))
	if _, err := os.Stat(filepath.Join(tmp, nfd)); err != nil {
		t.Skip("volume does not fold normal forms")
	}
	stored := func() string {
		es, err := os.ReadDir(tmp)
		ok(t, err)
		for _, e := range es {
			if e.Name() == nfc || e.Name() == nfd {
				return e.Name()
			}
		}
		t.Fatal("entry gone")
		return ""
	}
	for i := 0; i < 10; i++ {
		s := stored()
		checkCanon(t, "nfd spelling", filepath.Join(tmp, nfd, "s"), filepath.Join(tmp, s, "s"))
		checkCanon(t, "nfc spelling", filepath.Join(tmp, nfc, "s"), filepath.Join(tmp, s, "s"))
		other := nfd
		if s == nfd {
			other = nfc
		}
		ok(t, os.Rename(filepath.Join(tmp, s), filepath.Join(tmp, other)))
		checkCanon(t, "after form rename", filepath.Join(tmp, nfc, "s"), filepath.Join(tmp, stored(), "s"))
	}
}

// An ancestor deleted and made again (another case spelling, and the same
// one) between two calls, at once.
func TestZZCanonDeletedThenRecreatedAncestor(t *testing.T) {
	tmp := canonTemp(t)
	fold := foldsCase(t, tmp)
	ok(t, os.MkdirAll(filepath.Join(tmp, "Repo", "Wt", "State"), 0o700))
	for i := 0; i < 20; i++ {
		top, mid := "Repo", "Wt"
		if i%2 == 1 {
			top, mid = "repo", "wt"
		}
		want := filepath.Join(tmp, top, mid, "State")
		checkCanon(t, "live", filepath.Join(tmp, top, mid, "State"), want)
		if fold {
			checkCanon(t, "other spelling", filepath.Join(tmp, "REPO", "WT", "state"), want)
		}
		ok(t, os.RemoveAll(filepath.Join(tmp, top)))
		ntop, nmid := "repo", "wt"
		if i%2 == 1 {
			ntop, nmid = "Repo", "Wt"
		}
		ok(t, os.MkdirAll(filepath.Join(tmp, ntop, nmid, "State"), 0o700))
		if fold {
			checkCanon(t, "recreated, old spelling", filepath.Join(tmp, top, mid, "State"), filepath.Join(tmp, ntop, nmid, "State"))
		}
		checkCanon(t, "recreated", filepath.Join(tmp, ntop, nmid, "State"), filepath.Join(tmp, ntop, nmid, "State"))
	}
	// Only the innermost recreated, the ancestors untouched.
	if fold {
		base := filepath.Join(tmp, "Repo")
		if _, err := os.Stat(base); err != nil {
			base = filepath.Join(tmp, "repo")
		}
		base = canonicalByListing(t, base)
		for i := 0; i < 10; i++ {
			inner := "Wt"
			if i%2 == 0 {
				inner = "wt"
			}
			ok(t, os.RemoveAll(filepath.Join(base, "wt")))
			ok(t, os.MkdirAll(filepath.Join(base, inner, "State"), 0o700))
			checkCanon(t, "inner recreated", filepath.Join(base, "WT", "state"), filepath.Join(base, inner, "State"))
		}
	}
}

// A directory that disappears between calls: the answer is the cleaned path,
// as for any missing path.
func TestZZCanonAncestorGone(t *testing.T) {
	tmp := canonTemp(t)
	ok(t, os.MkdirAll(filepath.Join(tmp, "Gone", "x"), 0o700))
	checkCanon(t, "there", filepath.Join(tmp, "Gone", "x"), filepath.Join(tmp, "Gone", "x"))
	ok(t, os.RemoveAll(filepath.Join(tmp, "Gone")))
	checkCanon(t, "gone", filepath.Join(tmp, "gone", "x"), filepath.Join(tmp, "gone", "x"))
}
