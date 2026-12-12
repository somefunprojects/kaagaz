package changeset_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/claim"
)

// R117 B 3a review (fresh reviewer, Opus 5.5): rows of the front's rulings
// that 3a left without a test. All read the tree through walkFix.load, the
// 3a seam, so they run old and new on the same fixtures.

// Ruling (empty files + ambiguous exact pairs): same hash, one deleted and
// two untracked, only one sharing the deleted file's base name: pair that
// one, the other is "added".
func TestZZR117bWalk3aExactPairPrefersTheSameName(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("x", 30)
	f.write("src/x.txt", body)
	f.write("src/keep.txt", "k\n") // src/ is not emptied (that is TestR117bWalkEmptiedFolderIsItsDeletedFiles)
	f.commit()
	f.remove("src/x.txt")
	f.write("dst/w.txt", body)
	f.write("dst/x.txt", body)
	wantRows(t, f.load(), "renamed src/x.txt -> dst/x.txt 100%", "added dst/w.txt")
}

// Same ruling: two untracked partners with the same hash, neither sharing
// the base name: no guessing, nothing is paired.
func TestZZR117bWalk3aExactPairAmbiguousOneToManyIsUnpaired(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("x", 30)
	f.write("src/x.txt", body)
	f.write("src/keep.txt", "k\n") // src/ is not emptied (that is TestR117bWalkEmptiedFolderIsItsDeletedFiles)
	f.commit()
	f.remove("src/x.txt")
	f.write("p/q.txt", body)
	f.write("r/s.txt", body)
	wantRows(t, f.load(), "deleted src/x.txt", "added p/q.txt", "added r/s.txt")
}

// Same ruling, the other way: two deleted files with the same hash, one
// untracked copy whose name matches neither: nothing is paired.
func TestZZR117bWalk3aExactPairAmbiguousManyToOneIsUnpaired(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("x", 30)
	f.write("a/one.txt", body)
	f.write("b/two.txt", body)
	f.write("a/keep.txt", "k\n") // no folder is emptied
	f.write("b/keep.txt", "k\n")
	f.commit()
	f.remove("a/one.txt")
	f.remove("b/two.txt")
	f.write("c/three.txt", body)
	wantRows(t, f.load(), "deleted a/one.txt", "deleted b/two.txt", "added c/three.txt")
}

// Ruling: empty files are never paired (delete + added, KNOWN-LIMITS).
func TestZZR117bWalk3aEmptyFilesAreNeverPaired(t *testing.T) {
	f := newWalkFix(t)
	f.write("e.txt", "")
	f.write("keep.txt", "k\n")
	f.commit()
	f.move("e.txt", "moved/e.txt")
	wantRows(t, f.load(), "deleted e.txt", "added moved/e.txt")
}

// Pairing ruling, stability with an exact tie in likeness: one deleted
// file, two untracked candidates each one appended line away from it. The
// same pair and % on every load (a choice made in map order would differ).
func TestZZR117bWalk3aSimilarityTieIsStable(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("tie", 30)
	f.write("a.txt", body)
	f.write("keep.txt", "k\n")
	f.commit()
	f.remove("a.txt")
	f.write("x/m.txt", body+"one\n")
	f.write("y/n.txt", body+"two\n")
	first := rows(f.load())
	if !slices.ContainsFunc(first, func(r string) bool { return strings.HasPrefix(r, "renamed a.txt -> ") }) {
		t.Fatalf("rows %q, want a.txt paired with one candidate", first)
	}
	for i := range 11 {
		if got := rows(f.load()); !slices.Equal(got, first) {
			t.Fatalf("load %d: rows %q, first load %q", i+2, got, first)
		}
	}
}

// Pairing ruling: the paired file is not shown again in its new folder,
// and the folder's other new file still is (the 3a test's folder held
// only the moved file).
func TestZZR117bWalk3aMoveIntoNewFolderWithSibling(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", walkText("a", 40))
	f.commit()
	f.move("a.txt", "newdir/a.txt")
	f.write("newdir/b.txt", "brand new\n")
	wantRows(t, f.load(), "renamed a.txt -> newdir/a.txt 100%", "added newdir/b.txt")
}

// TestR117bWalkTopGitMetadataIsNoRow asserts an empty list, so a source
// that lists nothing passes it. With a control row: .git changes are no
// row while a real edit beside them still is.
func TestZZR117bWalk3aTopGitMetadataIsNoRowWithControl(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.writeMode(".git/hooks/pre-commit", "#!/bin/sh\nexit 0\n", 0o755)
	f.git("config", "x.y", "z")
	f.write("a.txt", "b\n")
	wantRows(t, f.load(), "modified a.txt")
}

// Ruling 5 (and its follow-on list): the file core.excludesFile names is
// one of the local rule files; changed after the base, the ignored line
// says claim.LocalRulesChanged (KEEP: today's localRulesChangedSince
// covers it; 3a tests only info/exclude).
func TestZZR117bWalk3aExcludesFileChanged(t *testing.T) {
	for _, changed := range []bool{false, true} {
		name := map[bool]string{false: "unchanged", true: "changed"}[changed]
		t.Run(name, func(t *testing.T) {
			f := newWalkFix(t)
			rules := filepath.Join(t.TempDir(), "global-ignore")
			f.git("config", "core.excludesFile", rules)
			f.write("a.txt", "a\n")
			f.commit()
			ex := &walkFix{t: t, dir: filepath.Dir(rules)}
			ex.write("global-ignore", "*.tmp\n")
			ex.touch("global-ignore", -48*time.Hour)
			f.write("y.tmp", "t\n")
			if changed {
				ex.write("global-ignore", "*.tmp\nsecret.txt\n")
				ex.touch("global-ignore", time.Hour)
				f.write("secret.txt", "hidden by a local rule\n")
			}
			cs := f.load()
			if cs.LocalRulesChanged != changed {
				t.Errorf("LocalRulesChanged %v, want %v", cs.LocalRulesChanged, changed)
			}
			line := ignoredLine(walkDoc(t, cs))
			if line == "" {
				t.Fatal("no ignored line")
			}
			if got := strings.Contains(line, claim.LocalRulesChanged); got != changed {
				t.Errorf("ignored line %q: says local rules changed = %v, want %v", line, got, changed)
			}
		})
	}
}
