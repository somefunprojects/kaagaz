package changeset_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Front's ruling 2 (R107): an untracked folder is one row per file, not
// git's one `dir/` row. KEEP.
func TestR117bWalkUntrackedFolderIsFileRows(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("pkg/x.go", "package pkg\n")
	f.write("pkg/y.go", "package pkg\n\nvar Y = 1\n")
	f.write("pkg/sub/z.go", "package sub\n")
	wantRows(t, f.load(), "added pkg/x.go", "added pkg/y.go", "added pkg/sub/z.go")
}

// The large-folder cut-off stays: an untracked folder over the examine
// bound (Options.ExamineFiles, ExamineBytes) is one row whose content is
// not read, and says so. KEEP.
func TestR117bWalkUntrackedFolderPastCutOffIsOneRow(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.opts.ExamineFiles = 2
	for i := range 3 {
		f.write(fmt.Sprintf("vendor/m%d.go", i), "package m\n")
	}
	f.write("small/one.go", "package small\n")
	cs := f.load()
	if len(cs.Files) != 2 {
		t.Fatalf("rows %q, want vendor/ as one row and small/one.go", rows(cs))
	}
	big := fileAt(cs, "vendor/")
	if big == nil || len(big.Changes) != 1 || big.Changes[0].Kind != changeset.KindUnexamined || !strings.Contains(big.Changes[0].Detail, "content is unknown") {
		t.Fatalf("vendor/: %+v, want one unexamined row", big)
	}
	if fc := fileAt(cs, "small/one.go"); fc == nil || fc.Status != changeset.Added {
		t.Fatalf("small/one.go: rows %q", rows(cs))
	}
}

// Past MaxNewFiles today the load fails and nothing is compared; after
// the switch the rows are cut, and the cut says "and N more". NAMED
// CHANGE.
func TestR117bWalkPastMaxNewFilesIsCut(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("a.txt", "b\n")
	f.opts.MaxNewFiles = 3
	for i := range 8 {
		f.write(fmt.Sprintf("n%d.txt", i), "n\n")
	}
	cs, err := f.loadErr()
	if err != nil {
		t.Fatalf("past MaxNewFiles the load fails: %v", err)
	}
	if fc := fileAt(cs, "a.txt"); fc == nil || fc.Status != changeset.Modified {
		t.Errorf("the tracked file's change is not shown past the cut: %q", rows(cs))
	}
	added := 0
	for _, fc := range cs.Files {
		if fc.Status == changeset.Added {
			added++
		}
	}
	if added == 0 || added > 3 {
		t.Errorf("%d new files listed, want 1..3 (MaxNewFiles): %q", added, rows(cs))
	}
	said := strings.Join(cs.Warnings, "\n")
	for _, fc := range cs.Files {
		said += "\n" + details(fc) + "\n" + strings.Join(fc.Labels, " ")
	}
	if want := fmt.Sprintf("and %d more", 8-added); !strings.Contains(said, want) {
		t.Errorf("the cut does not say %q:\n%s", want, said)
	}
}

// `git rm --cached` of an unchanged file: today no row (the disk equals
// the base); after the switch an untracked "no longer tracked" row (a
// gain, front's table). NAMED CHANGE.
func TestR117bWalkRmCachedIsNoLongerTracked(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.write("keep.txt", "k\n")
	f.commit()
	f.git("rm", "-q", "--cached", "a.txt")
	cs := f.load()
	if len(cs.Files) != 1 {
		t.Fatalf("rows %q, want one row for a.txt", rows(cs))
	}
	fc := cs.Files[0]
	if fc.Path() != "a.txt" {
		t.Fatalf("row %q, want a.txt", row(fc))
	}
	if said := details(fc) + " " + strings.Join(fc.Labels, " "); !strings.Contains(said, "no longer tracked") {
		t.Errorf("a.txt: %q does not say \"no longer tracked\"", said)
	}
}
