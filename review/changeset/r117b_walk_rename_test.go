package changeset_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// walkText is n distinct lines, so that similarity is about the lines and
// not about repeats.
func walkText(tag string, n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%s line %d of the moved file\n", tag, i)
	}
	return b.String()
}

// Front's ruling 1 (2026-12-06): a plain `mv a b` an agent makes without
// git add is ONE "renamed a → b" item (exact, by blob hash), not git's
// deleted + untracked. Today's walk already pairs it: KEEP.
func TestR117bWalkPlainMoveIsOneRename(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", walkText("a", 40))
	f.write("keep.txt", "keep\n")
	f.commit()
	f.move("a.txt", "b.txt")
	cs := f.load()
	wantRows(t, cs, "renamed a.txt -> b.txt 100%")
	fc := cs.Files[0]
	for _, c := range fc.Changes {
		if c.Kind != changeset.KindRename {
			t.Errorf("a move with no edit has a %v change: %+v", c.Kind, c)
		}
	}
}

// The moved file's new folder is not shown again as an untracked folder
// (Pairing ruling: pair against the expanded untracked files; never show
// the paired file again in its folder). KEEP.
func TestR117bWalkMoveIntoNewFolderIsOneRename(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", walkText("a", 40))
	f.commit()
	f.move("a.txt", "newdir/deeper/a.txt")
	wantRows(t, f.load(), "renamed a.txt -> newdir/deeper/a.txt 100%")
}

// Moved and edited: one similarity pair over deleted × untracked, and the
// edit shown as a hunk of the renamed file. KEEP.
func TestR117bWalkMovedAndEditedPairs(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("a", 40)
	f.write("a.txt", body)
	f.commit()
	f.move("a.txt", "b.txt")
	f.write("b.txt", body+"one more line\n")
	cs := f.load()
	if len(cs.Files) != 1 {
		t.Fatalf("rows %q, want one renamed item", rows(cs))
	}
	fc := cs.Files[0]
	if fc.Status != changeset.Renamed || fc.OldPath != "a.txt" || fc.NewPath != "b.txt" || fc.Similarity < 90 || fc.Similarity == 100 {
		t.Fatalf("row %q, want renamed a.txt -> b.txt at 90-99%%", row(fc))
	}
	hunks := 0
	for _, c := range fc.Changes {
		if c.Kind == changeset.KindHunk {
			hunks++
		}
	}
	if hunks != 1 {
		t.Errorf("%d hunks, want the one added line", hunks)
	}
}

// Pairing ruling, stability: the same disk state gives the same pairs and
// the same % on every load, whatever the order files are listed or read
// in. Two deleted × three untracked files, each pair a near tie, loaded
// eight times. KEEP.
func TestR117bWalkSimilarityPairsAreStable(t *testing.T) {
	f := newWalkFix(t)
	a, b := walkText("alpha", 30), walkText("beta", 30)
	f.write("src/a.txt", a)
	f.write("src/b.txt", b)
	f.commit()
	f.remove("src/a.txt")
	f.remove("src/b.txt")
	// each deleted file has two candidates, one line apart in likeness
	f.write("dst/a1.txt", a+"x\n")
	f.write("dst/a2.txt", a+"x\ny\n")
	f.write("dst/b1.txt", b+"z\n")
	first := rows(f.load())
	renamed := 0
	for _, r := range first {
		if strings.HasPrefix(r, "renamed ") {
			renamed++
		}
	}
	if renamed != 2 {
		t.Fatalf("rows %q, want two renamed pairs", first)
	}
	for i := range 7 {
		if got := rows(f.load()); !slices.Equal(got, first) {
			t.Fatalf("load %d: rows\n  %s\nfirst load:\n  %s", i+2, strings.Join(got, "\n  "), strings.Join(first, "\n  "))
		}
	}
}

// Pairing ruling: a file moved and turned from LF to CRLF pairs (the
// probe's 3-line fix, CR stripped for likeness). Today's walk shows a
// deleted and an added file. NAMED CHANGE.
func TestR117bWalkMovedToCRLFPairs(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	body := walkText("a", 40)
	f.write("a.txt", body)
	f.commit()
	f.remove("a.txt")
	f.write("b.txt", strings.ReplaceAll(body, "\n", "\r\n"))
	cs := f.load()
	if len(cs.Files) != 1 {
		t.Fatalf("rows %q, want one renamed item", rows(cs))
	}
	if fc := cs.Files[0]; fc.Status != changeset.Renamed || fc.OldPath != "a.txt" || fc.NewPath != "b.txt" {
		t.Fatalf("row %q, want renamed a.txt -> b.txt", row(fc))
	}
}

// Front's ruling 1: copies are "added" (git's copy detection off). A copy
// of an unchanged file is "added" today too: KEEP.
func TestR117bWalkCopyOfUnchangedFileIsAdded(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("a", 40)
	f.write("a.txt", body)
	f.commit()
	f.write("b.txt", body)
	wantRows(t, f.load(), "added b.txt")
}

// A copy of a file that is itself edited is "copied from a.txt" today;
// after the switch it is "added". NAMED CHANGE.
func TestR117bWalkCopyOfEditedFileIsAdded(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	body := walkText("a", 40)
	f.write("a.txt", body)
	f.commit()
	f.write("a.txt", body+"tail\n")
	f.write("b.txt", body)
	wantRows(t, f.load(), "modified a.txt", "added b.txt")
}
