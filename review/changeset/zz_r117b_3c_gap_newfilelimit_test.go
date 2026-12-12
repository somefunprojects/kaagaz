package changeset_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B 3c gap, the new-file limit (regress_test.go TestNewFileLimit).
// The walk refused a load past Options.MaxNewFiles; git's list shows the
// first MaxNewFiles new files and says how many more are not shown (review
// DECISIONS "Past MaxNewFiles the rows are cut, 'and N more'"; fromgit.go
// gitTree). The review passes no MaxNewFiles, so its limit is
// DefaultMaxNewFiles (a million).

// The ruled shape: the first ten rows, and the warning the review shows as
// its notice row ("warning: ..."). Passes.
func TestZZR117b3cGapNewFileLimitCutRowsAndWarning(t *testing.T) {
	f := gap3cNewFileLimitFix(t)
	f.opts.MaxNewFiles = 10
	cs := f.load()
	// the front's ruling (R117 B hiding #4): the cut is one more row, at
	// changeset.CutPath, that can never be ticked
	if cut := fileAt(cs, changeset.CutPath); cut == nil || !strings.Contains(details(cut), "20 more new files not shown") {
		t.Errorf("no cut row saying 20 more: %q", rows(cs))
	}
	files := slices.DeleteFunc(slices.Clone(cs.Files), func(fc *changeset.FileChange) bool { return fc.Path() == changeset.CutPath })
	if len(files) != 10 {
		t.Errorf("%d rows, want the first 10: %q", len(files), rows(cs))
	}
	for i, fc := range files {
		if want := fmt.Sprintf("n%02d.txt", i); fc.Path() != want || fc.Status != changeset.Added {
			t.Errorf("row %d: %s, want added %s", i, row(fc), want)
		}
	}
	want := "30 new files are listed: the first 10 are shown, and 20 more are not (Options.MaxNewFiles)"
	if !slices.Contains(cs.Warnings, want) {
		t.Errorf("warnings %q, want %q", cs.Warnings, want)
	}
	f.opts.MaxNewFiles = 30
	if cs = f.load(); len(cs.Files) != 30 || len(cs.Warnings) != 0 {
		t.Errorf("at the limit: %d rows, warnings %q", len(cs.Files), cs.Warnings)
	}
}

// A cut load is not a complete one: the files not shown are a change the
// person cannot review, so the load must carry an atom that keeps it from
// counting as covered (as an untracked folder past ExamineFiles is one
// unexamined row, and an unconfirmed unreadable folder one unreadable
// change). Today the cut is a warning only: every change is text and
// Verify passes; reviewdoc's Progress.Done (Complete, not Torn, every item
// reviewed) does not read Warnings, so ticking the ten rows reads as done.
// The same holds for git's own row cap (gitlist DefaultMaxRows, 200,000:
// "git's list was cut"). FAILS today.
func TestZZR117b3cGapNewFileLimitCutIsNotComplete(t *testing.T) {
	f := gap3cNewFileLimitFix(t)
	f.opts.MaxNewFiles = 10
	cs := f.load()
	held := false
	for _, c := range cs.Changes() {
		if c.Kind == changeset.KindUnexamined || c.Kind == changeset.KindUnreadable {
			held = true
		}
	}
	if !held && !cs.Torn {
		t.Errorf("20 new files not shown, and no change says so (rows %d, Verify %v, warnings %q)",
			len(cs.Files), cs.Verify(), strings.Join(cs.Warnings, "; "))
	}
}

func gap3cNewFileLimitFix(t *testing.T) *walkFix {
	t.Helper()
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	for i := range 30 {
		f.write(fmt.Sprintf("n%02d.txt", i), "x\n")
	}
	return f
}
