package changeset_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Reviewer attacks on the R117 B hiding fixes (t3/r117b-hiding-fixes,
// 5f5381aff). Each names the fix and the variant.

// shownOrRefused fails unless p is a row, or the change set cannot be taken
// as all reviewed (Verify refuses): either way the person is not told "done"
// over a change they never saw.
func shownOrRefused(t *testing.T, cs *changeset.ChangeSet, p string) {
	t.Helper()
	for _, fc := range cs.Files {
		if strings.HasPrefix(p, fc.Path()) || fc.Path() == p {
			return
		}
	}
	if err := cs.Verify(); errors.Is(err, changeset.ErrUnverifiable) {
		return
	}
	t.Fatalf("%s is in no row and Verify passes: rows %q, warnings %q", p, rows(cs), cs.Warnings)
}

// #5: a stray .git below a hollow folder inside an untracked folder that
// has files (git lists only the outer folder; the inner one is never
// looked at).
func TestZZR117bHidingStrayGitInsideUntrackedFolder(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("new/a.txt", "n\n")
	f.write("new/deep/.git/payload.sh", "evil\n")
	shownOrRefused(t, f.load(), "new/deep/.git/")
}

// #5: the same below a tracked folder: t/sub is untracked with a file, and
// t/sub/deep holds only a .git.
func TestZZR117bHidingStrayGitBelowUntrackedSubfolder(t *testing.T) {
	f := newWalkFix(t)
	f.write("t/k.txt", "k\n")
	f.commit()
	f.write("t/sub/x.txt", "x\n")
	f.write("t/sub/deep/.git/payload.sh", "evil\n")
	shownOrRefused(t, f.load(), "t/sub/deep/.git/")
}

// #5: a .git file whose gitdir points nowhere is not a repository (git
// enters the folder), and its own bytes are in no list.
func TestZZR117bHidingStrayGitFileBadGitdir(t *testing.T) {
	f := newWalkFix(t)
	f.write("f/k.txt", "k\n")
	f.commit()
	f.write("f/.git", "gitdir: /nonexistent/where\nrm -rf ~\n")
	shownOrRefused(t, f.load(), "f/.git")
}

// #5: a .git folder shaped like a repository (HEAD, objects, refs) whose
// HEAD git rejects: git does not take it for a repository, so the folder's
// .git holds unshown files.
func TestZZR117bHidingStrayGitFakeHead(t *testing.T) {
	f := newWalkFix(t)
	f.write("f/k.txt", "k\n")
	f.commit()
	f.write("f/.git/HEAD", "not a ref\n")
	f.write("f/.git/objects/x", "")
	f.write("f/.git/refs/x", "")
	f.write("f/.git/payload.sh", "evil\n")
	f.write("f/new.txt", "new\n") // git lists it: it did not take f for a repository
	cs := f.load()
	if fileAt(cs, "f/new.txt") == nil {
		t.Skipf("git took f for a repository: %q", rows(cs))
	}
	shownOrRefused(t, cs, "f/.git/")
}

// #5: more than 4,096 hollow folders: the one past the bound with a .git
// is only a warning, and the review can still be verified.
func TestZZR117bHidingStrayGitPastHollowBound(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	for i := range 4100 {
		if err := os.MkdirAll(f.abs(fmt.Sprintf("e%04d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.write("zz/.git/payload.sh", "evil\n")
	shownOrRefused(t, f.load(), "zz/.git/")
}

// #2: a case-only rename of a folder (Dir → dir) on a disk that ignores
// case: its file is a rename, not hidden.
func TestZZR117bHidingCaseRenameFolder(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write("Dir/x.go", "package x\n")
	f.write("b.go", "package b\n")
	f.commit()
	f.move("Dir", "dir")
	cs := f.load()
	if fc := fileAt(cs, "dir/x.go"); fc == nil || fc.Status != changeset.Renamed || fc.OldPath != "Dir/x.go" {
		t.Fatalf("dir/x.go is not Dir/x.go renamed: %q", rows(cs))
	}
}

// #2: a case-only rename with an edit.
func TestZZR117bHidingCaseRenameWithEdit(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write("a.go", "package a\n\nfunc A() {}\n\nfunc B() {}\n\nfunc C() {}\n")
	f.commit()
	f.remove("a.go")
	f.write("A.go", "package a\n\nfunc A() {}\n\nfunc B() {}\n\nfunc C() { _ = 1 }\n")
	cs := f.load()
	fc := fileAt(cs, "A.go")
	if fc == nil || fc.Status != changeset.Renamed || fc.OldPath != "a.go" {
		t.Fatalf("A.go is not a.go renamed: %q", rows(cs))
	}
	if len(cs.Files) != 1 {
		t.Errorf("rows %q, want one", rows(cs))
	}
}

// #2: a tracked file a.LOG (force-added past *.log) renamed a.log: the new
// name is ignored only when case counts, so the case-kept listing drops it.
func TestZZR117bHidingCaseRenameIntoIgnoredCase(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write(".gitignore", "*.log\n")
	f.write("a.LOG", "x\n")
	f.git("add", "-f", "a.LOG")
	f.commit()
	f.move("a.LOG", "a.log")
	cs := f.load()
	if fc := fileAt(cs, "a.log"); fc == nil || fc.Status != changeset.Renamed {
		t.Fatalf("a.LOG → a.log is not shown: %q", rows(cs))
	}
}

// #2: a negated rule in another case (!KEEP.LOG after *.log) keeps
// keep.log listed only when case is ignored; with a case-only rename
// beside it the two listings are the same length, and the rename is lost.
func TestZZR117bHidingCaseRenameBesideNegatedRule(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write(".gitignore", "*.log\n!KEEP.LOG\n")
	f.write("a.go", "package a\n")
	f.commit()
	f.write("keep.log", "kept\n")
	f.move("a.go", "A.go")
	cs := f.load()
	if fc := fileAt(cs, "A.go"); fc == nil || fc.Status != changeset.Renamed {
		t.Fatalf("A.go rename is not shown: %q", rows(cs))
	}
}

// #4: exactly at MaxNewFiles there is no cut row; one past, there is.
func TestZZR117bHidingCutExactlyAtCap(t *testing.T) {
	for _, tc := range []struct {
		n   int
		cut bool
	}{{3, false}, {4, true}} {
		t.Run(fmt.Sprint(tc.n), func(t *testing.T) {
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			f.commit()
			for i := range tc.n {
				f.write(fmt.Sprintf("n%d.txt", i), "n\n")
			}
			f.opts.MaxNewFiles = 3
			cs := f.load()
			if got := fileAt(cs, changeset.CutPath) != nil; got != tc.cut {
				t.Fatalf("%d new files, cap 3: cut row %v, want %v: %q", tc.n, got, tc.cut, rows(cs))
			}
		})
	}
}

// #4: a cut set's save falls back to a full load, which keeps the cut row.
func TestZZR117bHidingCutAfterSave(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("a.txt", "a2\n")
	for i := range 5 {
		f.write(fmt.Sprintf("n%d.txt", i), "n\n")
	}
	f.opts.MaxNewFiles = 2
	cs := f.load()
	f.write("a.txt", "a3\n")
	c := f.saveRows(cs, []string{"a.txt"})
	if fileAt(c, changeset.CutPath) == nil {
		t.Fatalf("cut row lost after a save: %q", rows(c))
	}
}

// #4: the cut row survives the remote's JSON (the whole ChangeSet is the
// payload) as a row that is still Unreadable.
func TestZZR117bHidingCutRoundTripsJSON(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	for i := range 5 {
		f.write(fmt.Sprintf("n%d.txt", i), "n\n")
	}
	f.opts.MaxNewFiles = 2
	raw, err := json.Marshal(f.load())
	if err != nil {
		t.Fatal(err)
	}
	var back changeset.ChangeSet
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if fc := fileAt(&back, changeset.CutPath); fc == nil || fc.Status != changeset.Unreadable {
		t.Fatalf("cut row after JSON: %q", rows(&back))
	}
}

// #3: a submodule partly converted: one file now tracked by the outer
// index while the submodule's .git stays, another file edited and left to
// the submodule. The edit is a row, or the submodule's own row says its
// content changed.
func TestZZR117bHidingSubmodulePartlyConverted(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run(fmt.Sprint("keep .git ", keep), func(t *testing.T) {
			f := newWalkFix(t)
			sub := newWalkFix(t)
			sub.write("a.txt", "a\n")
			sub.write("b.txt", "b\n")
			sub.commit()
			f.write("top.txt", "t\n")
			f.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", sub.dir, "s")
			f.commit()
			f.git("rm", "-q", "--cached", "s")
			f.move("s/.git", "s.git-away")
			f.write("s/a.txt", "a, edited\n")
			f.git("add", "s/a.txt")
			if keep {
				f.move("s.git-away", "s/.git")
			}
			f.write("s/b.txt", "b, edited\n")
			t.Logf("status %q", f.git("status", "--porcelain", "-uall"))
			cs := f.load()
			t.Logf("rows %q", rows(cs))
			if fileAt(cs, "s/a.txt") == nil {
				t.Errorf("s/a.txt (outer index, edited) not shown")
			}
			if fileAt(cs, "s/b.txt") == nil && fileAt(cs, "s/") == nil && fileAt(cs, "s") == nil {
				t.Errorf("s/b.txt's edit not shown")
			}
		})
	}
}

// #1: nested confine: the confined folder and its parent both untracked.
func TestZZR117bHidingConfineNestedNew(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("n/m/x.txt", "x\n")
	f.write("n/m/d/y.txt", "y\n")
	f.write("n/z.txt", "z\n")
	f.opts.Confine = true
	wantRows(t, f.loadSub("n/m"), "added x.txt", "added d/y.txt")
}

// #1: a confined new folder: a save there shows the edit (Refresh or a
// full load), and Moved is quiet right after the load.
func TestZZR117bHidingConfineNewSaveAndMoved(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("n/x.txt", "x\n")
	f.opts.Confine = true
	cs := f.loadSub("n")
	if p := f.moved(cs); p != "" {
		t.Errorf("Moved right after the load: %q", p)
	}
	f.write("n/x.txt", "x2\n")
	f.write("n/w.txt", "w\n")
	c, err := cs.Refresh(t.Context(), []string{"x.txt"}, nil, nil)
	if err == nil && fileAt(c, "x.txt") == nil {
		t.Fatalf("refresh rows %q", rows(c))
	}
	if p := f.moved(cs); p == "" {
		t.Errorf("Moved quiet after an edit and a new file in the confined folder")
	}
}
