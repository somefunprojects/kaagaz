package changeset_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A file nobody changed, whose name the base holds decomposed (NFD, as
// committed on Linux) and the disk shows composed (NFC, as macOS git reads
// it with core.precomposeunicode), is the base's file: no row. The proof
// is the one the load already uses for case: both names are the same
// object on disk. A name that also differs in case stays a rename.

const (
	nfdName = "cafe\u0301.go"
	nfcName = "caf\u00e9.go"
)

// formBlind skips unless the test's disk takes both Unicode forms of a
// name for one file (APFS); a disk that keeps bytes (ext4) holds two.
func formBlind(t *testing.T, f *walkFix) {
	t.Helper()
	p := filepath.Join(f.dir, "probe\u00e9")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(p)
	a, errA := os.Lstat(p)
	b, errB := os.Lstat(filepath.Join(f.dir, "probee\u0301"))
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skip("the disk keeps the bytes of a name: both Unicode forms are two files here (macOS APFS rig)")
	}
}

// nfdBase commits files (path -> text) with names kept as given
// (core.precomposeunicode off), then turns composing back on, as git on a
// Mac reads a tree committed on Linux. It returns the base.
func nfdBase(t *testing.T, files map[string]string) *walkFix {
	t.Helper()
	f := newWalkFix(t)
	formBlind(t, f)
	f.git("config", "core.precomposeunicode", "false")
	f.write("a.go", "package a\n")
	for p, s := range files {
		f.write(p, s)
	}
	f.commit()
	return f
}

// toNFC removes the base's file at p and writes text under its composed
// name, then turns composing on.
func (f *walkFix) toNFC(p, text string) {
	f.t.Helper()
	f.remove(p)
	if strings.Contains(p, "/") {
		f.remove(filepath.Dir(p))
	}
	f.write(strings.ReplaceAll(p, "e\u0301", "\u00e9"), text)
	f.git("config", "core.precomposeunicode", "true")
}

func TestNFDBaseUnstagedNFCNoRow(t *testing.T) {
	f := nfdBase(t, map[string]string{nfdName: "package a\n"})
	f.toNFC(nfdName, "package a\n")
	cs := f.load()
	wantRows(t, cs)
	if p := f.moved(cs); p != "" {
		t.Fatalf("at rest, Moved names %q", p)
	}
}

func TestNFDBaseStagedNFCNoRow(t *testing.T) {
	f := nfdBase(t, map[string]string{nfdName: "package a\n"})
	f.toNFC(nfdName, "package a\n")
	f.git("add", nfcName)
	cs := f.load()
	wantRows(t, cs)
	if p := f.moved(cs); p != "" {
		t.Fatalf("at rest, Moved names %q", p)
	}
}

// The base holds the composed name; the disk and the index the decomposed
// one (composing off): git pairs them itself, and the load keeps that.
func TestNFDBaseNFCBaseStagedNFDAsGitPairs(t *testing.T) {
	f := newWalkFix(t)
	formBlind(t, f)
	f.write("a.go", "package a\n")
	f.write(nfcName, "package a\n")
	base := strings.TrimSpace(f.commit())
	blob := strings.TrimSpace(f.git("rev-parse", base+":"+nfcName))
	f.remove(nfcName)
	f.write(nfdName, "package a\n")
	f.git("config", "core.precomposeunicode", "false")
	f.git("update-index", "--force-remove", nfcName)
	f.git("update-index", "--add", "--cacheinfo", "100644,"+blob+","+nfdName)
	cs := f.load()
	wantRows(t, cs, "renamed "+nfcName+" -> "+nfdName+" 100%")
	if p := f.moved(cs); p != "" {
		t.Fatalf("at rest, Moved names %q", p)
	}
}

func TestNFDBaseFolderInOtherForm(t *testing.T) {
	p := "cafe\u0301/x.go"
	f := nfdBase(t, map[string]string{p: "package x\n"})
	f.toNFC(p, "package x\n")
	cs := f.load()
	wantRows(t, cs)
	if m := f.moved(cs); m != "" {
		t.Fatalf("at rest, Moved names %q", m)
	}
}

// The content changed too: a changed file under the base's name, with its
// real diff, not an added one.
func TestNFDBaseContentChangedIsChangedUnderBaseName(t *testing.T) {
	f := nfdBase(t, map[string]string{nfdName: "package a\n"})
	f.toNFC(nfdName, "package a\n\nvar x = 1\n")
	cs := f.load()
	wantRows(t, cs, "modified "+nfdName)
	if m := f.moved(cs); m != "" {
		t.Fatalf("at rest, Moved names %q", m)
	}
}

func TestNFDBaseStagedThenEdited(t *testing.T) {
	f := nfdBase(t, map[string]string{nfdName: "package a\n"})
	f.toNFC(nfdName, "package a\n")
	f.git("add", nfcName)
	f.write(nfcName, "package a\n\nvar y = 2\n")
	cs := f.load()
	wantRows(t, cs, "modified "+nfdName)
	if m := f.moved(cs); m != "" {
		t.Fatalf("at rest, Moved names %q", m)
	}
}

func TestNFDBaseSymlinkNoRow(t *testing.T) {
	f := nfdBase(t, nil)
	if err := os.Symlink("a.go", f.abs("linke\u0301")); err != nil {
		t.Fatal(err)
	}
	f.commit()
	f.remove("linke\u0301")
	if err := os.Symlink("a.go", f.abs("link\u00e9")); err != nil {
		t.Fatal(err)
	}
	f.git("config", "core.precomposeunicode", "true")
	cs := f.load()
	wantRows(t, cs)
	if m := f.moved(cs); m != "" {
		t.Fatalf("at rest, Moved names %q", m)
	}
}

// The base holds both forms as two files (committed on Linux); a Mac
// disk holds one file for both. No name is new, so the fold drops
// nothing: the rows are git's, as before.
func TestNFDBaseBothFormsInBase(t *testing.T) {
	f := nfdBase(t, map[string]string{nfdName: "package a\n"})
	f.write("b.go", "package b\n")
	f.commit()
	bBlob := strings.TrimSpace(f.git("rev-parse", "HEAD:b.go"))
	f.git("update-index", "--add", "--cacheinfo", "100644,"+bBlob+","+nfcName)
	f.git("commit", "-q", "-m", "both forms")
	if out := f.git("-c", "core.quotepath=false", "ls-tree", "--name-only", "HEAD"); !strings.Contains(out, nfcName) || !strings.Contains(out, nfdName) {
		t.Fatalf("premise: the base does not hold both forms: %q", out)
	}
	f.git("config", "core.precomposeunicode", "true")
	cs := f.load()
	wantRows(t, cs, "modified "+nfcName) // the disk file holds the NFD entry's bytes
}

// A hard link is two names, even to one object: the composed name linked
// to the base's decomposed file keeps its added row. On Linux the link is
// made under the composed name itself (the form step never runs there);
// on a Mac, whose disk takes both spellings for one name, the composed
// file gets a second name beside it. Runs on every system that links.
func TestNFDBaseHardLinkKeepsAddedRow(t *testing.T) {
	f := newWalkFix(t)
	f.git("config", "core.precomposeunicode", "false")
	f.write("a.go", "package a\n")
	f.write(nfdName, "package a\n")
	f.commit()
	want := []string{"added " + nfcName}
	if err := os.Link(f.abs(nfdName), f.abs(nfcName)); err != nil { // the disk folds the form: one name
		f.toNFC(nfdName, "package a\n")
		if err := os.Link(f.abs(nfcName), f.abs("hard.go")); err != nil {
			t.Skip("hard links not made here: ", err)
		}
		want = append(want, "added hard.go")
	}
	wantRows(t, f.load(), want...)
}

// Two base names of one composed form (NFC and NFD, committed on Linux)
// and a third spelling staged: the form is ambiguous, no row is dropped,
// and every load shows the same rows.
func TestNFDBaseAmbiguousFormKeepsRowsEveryLoad(t *testing.T) {
	const nfc3, nfd3, third = "\u1ead.go", "a\u0323\u0302.go", "\u00e2\u0323.go"
	f := nfdBase(t, map[string]string{nfc3: "package a\n"})
	f.write("b.go", "package b\n")
	f.commit()
	blob := strings.TrimSpace(f.git("rev-parse", "HEAD:"+nfc3))
	f.git("update-index", "--add", "--cacheinfo", "100644,"+strings.TrimSpace(f.git("rev-parse", "HEAD:b.go"))+","+nfd3)
	f.git("commit", "-q", "-m", "both forms")
	f.git("update-index", "--add", "--cacheinfo", "100644,"+blob+","+third)
	first := rows(f.load())
	if fc := slices.Index(first, "added "+third); fc < 0 {
		t.Fatalf("the third spelling, staged, is not an added row: %q", first)
	}
	for i := range 20 {
		if got := rows(f.load()); !slices.Equal(got, first) {
			t.Fatalf("load %d: %q, the first: %q", i, got, first)
		}
	}
}
