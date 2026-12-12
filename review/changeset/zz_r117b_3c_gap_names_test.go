package changeset_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"golang.org/x/text/unicode/norm"
)

// R117 B 3c gap, case and Unicode names (review2_test.go
// TestReview2CaseAndNormalization and TestReview2Scenarios/odd_names,
// property_test.go TestPropertyNoUnshownChangeAtExitZero). On a Mac git
// runs with core.ignorecase and core.precomposeunicode (git init sets
// both from the disk): it hands back every name in NFC and matches index
// names to the disk without case. The walk took names as the bytes the
// folder listing gives.

func gap3cNamesFoldingDisk(t *testing.T, f *walkFix, from, to string) {
	t.Helper()
	a, errA := os.Lstat(f.abs(from))
	b, errB := os.Lstat(f.abs(to))
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skipf("a disk that tells %q from %q apart", from, to)
	}
}

// A case-only rename of a tracked file (a.go to A.GO) is a rename, as the
// walk showed it. git's list shows nothing: git status sees no change and
// a commit keeps a.go, so the rename the person sees in the folder is not
// in the review (and would not reach the repository). FAILS today.
func TestZZR117b3cGapNamesCaseOnlyRenameIsShown(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.go", "package a\n")
	f.write("b.go", "package a\n\nvar B = 1\n")
	f.commit()
	f.move("a.go", "A.GO")
	gap3cNamesFoldingDisk(t, f, "a.go", "A.GO")
	cs := f.load()
	if fc := fileAt(cs, "A.GO"); fc == nil || fc.Status != changeset.Renamed || fc.OldPath != "a.go" {
		t.Errorf("case-only rename a.go -> A.GO not shown; rows %q", rows(cs))
	}
}

// An NFC to NFD rename of a tracked file: a Mac's disk finds the file
// under either form, git (precomposeunicode) sees no change, and a commit
// records nothing. Not a gap: no row, as git. Passes.
func TestZZR117b3cGapNamesNFCToNFDRenameIsNoChange(t *testing.T) {
	f := newWalkFix(t)
	nfc, nfd := "café.txt", "café.txt"
	f.write(nfc, "x\n")
	f.commit()
	f.move(nfc, nfd)
	gap3cNamesFoldingDisk(t, f, nfc, nfd)
	cs := f.load()
	wantRows(t, cs)
	if p := f.moved(cs); p != "" {
		t.Errorf("Moved right after the load: %q", p)
	}
}

// New files with odd names, an NFD one among them, each a row with its
// bytes on disk. git names the NFD file in NFC, the name a commit records
// and the name the disk opens it by; the row is under that name, so the
// recount by folder listing (NFD) and the load (NFC) spell it two ways.
// Not a gap: the change is shown, with its bytes. Passes.
func TestZZR117b3cGapNamesOddNewNamesAreShown(t *testing.T) {
	f := newWalkFix(t)
	f.write("keep.txt", "keep\n")
	f.commit()
	names := []string{"new\nline.txt", `quo"te.txt`, "-dash.txt", "--", "back\\slash", " lead", "trail ", "tab\there",
		"é-nfc", "é-nfd", "*", "?", "a.go~", ":colon", "...", "-rf/--help", "café/x.txt"}
	for _, n := range names {
		f.write(n, "x "+n+"\n")
	}
	cs := f.load()
	if len(cs.Files) != len(names) {
		t.Errorf("%d rows, want %d: %q", len(cs.Files), len(names), rows(cs))
	}
	for _, n := range names {
		p := norm.NFC.String(n) // git's name for it on a Mac (precomposeunicode)
		fc := fileAt(cs, p)
		if fc == nil {
			fc = fileAt(cs, n)
		}
		if fc == nil || fc.Status != changeset.Added {
			t.Errorf("%q: no added row; rows %q", n, rows(cs))
			continue
		}
		if !bytes.Equal(fc.New.Data, []byte("x "+n+"\n")) {
			t.Errorf("%q: holds %q", n, fc.New.Data)
		}
		if strings.ContainsRune(n, '́') && fc.NewPath != p {
			t.Logf("%q: listed as %q", n, fc.NewPath)
		}
	}
	if err := cs.Verify(); err != nil {
		t.Error(err)
	}
	if p := f.moved(cs); p != "" {
		t.Errorf("Moved right after the load: %q", p)
	}
}
