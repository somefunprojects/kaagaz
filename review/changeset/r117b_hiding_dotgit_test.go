package changeset_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B hiding #5 (front's ruling): a .git git does not take for a
// repository is one unexamined row (D/.git/, or D/.git for a file) below
// folders git calls empty; in a tracked folder every .git is the .git
// metadata row (KindNested at D/.git: shown, never read, under Internals;
// TestR117bWalkNestedGitMetadataIsOneRow).
func TestR117bHidingStrayGitIsARow(t *testing.T) {
	for _, tc := range []struct {
		name, payload, also, at string
		kind                    changeset.Kind
	}{
		{"in a tracked folder", "t/.git/payload.sh", "t/k.txt", "t/.git", changeset.KindNested},
		{"below a hollow folder", "x/y/.git/payload.sh", "", "x/y/.git/", changeset.KindUnexamined},
		{"a .git file, no gitdir, tracked folder", "f/.git", "f/k.txt", "f/.git", changeset.KindNested},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			if tc.also != "" {
				f.write(tc.also, "k\n")
			}
			f.commit()
			f.write(tc.payload, "evil\n")
			cs := f.load()
			fc := fileAt(cs, tc.at)
			if fc == nil || len(fc.Changes) != 1 || fc.Changes[0].Kind != tc.kind ||
				tc.kind == changeset.KindUnexamined && fc.Changes[0].Detail != changeset.StrayGitDetail {
				t.Fatalf("no %v row at %s: %q", tc.kind, tc.at, rows(cs))
			}
			if len(cs.Files) != 1 {
				t.Errorf("rows %q, want the one .git row", rows(cs))
			}
		})
	}
}

// A folder git calls empty for another reason (only ignored files, or
// nothing) is still no row.
func TestR117bHidingHollowWithoutGitIsNoRow(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "*.log\n")
	f.write("a.txt", "a\n")
	f.commit()
	f.write("ign/x.log", "noise\n")
	f.write("ign/deep/y.log", "noise\n")
	cs := f.load()
	wantRows(t, cs)
}

// Inside an untracked folder git lists whole, a folder its ignore rules
// leave out is not looked through: a .git there is ignored with it.
func TestR117bHidingIgnoredInsideNewFolderIsNoRow(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "nm/\n")
	f.write("a.txt", "a\n")
	f.commit()
	f.write("new/a.txt", "n\n")
	f.write("new/nm/x/.git/payload.sh", "ignored\n")
	wantRows(t, f.load(), "added new/a.txt")
}

// R117 B hiding review BIG 2, front's ruling: a .git in a folder git
// entered is stray whatever it holds (TestZZR117bHidingStrayGitFakeHead,
// ...BadGitdir). Below a hollow folder git decides: in a folder ignore
// rules leave out, any .git is no row, as any ignored path; elsewhere one
// git does not take for a repository is a row.
func TestR117bHidingIgnoredFolderBelowHollowIsNoRow(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(f *walkFix)
		row  bool
	}{
		{"a repository", func(f *walkFix) { f.write("h/v/r/x.txt", "x\n"); f.git("init", "-q", f.abs("h/v/r")) }, false},
		{"a .git file to a repository", func(f *walkFix) {
			f.git("init", "-q", "--separate-git-dir", f.abs("h/v/meta"), f.abs("h/v/r"))
		}, false},
		{"a .git file to nowhere", func(f *walkFix) { f.write("h/v/r/.git", "gitdir: /nonexistent\n") }, false},
		{"a HEAD git rejects", func(f *walkFix) {
			f.write("h/v/r/.git/HEAD", "not a ref\n")
			f.write("h/v/r/.git/objects/x", "")
			f.write("h/v/r/.git/refs/x", "")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWalkFix(t)
			f.write(".gitignore", "v/\n")
			f.write("a.txt", "a\n")
			f.commit()
			tc.make(f)
			cs := f.load()
			if got := fileAt(cs, "h/v/r/.git/") != nil || fileAt(cs, "h/v/r/.git") != nil; got != tc.row {
				t.Fatalf("row at h/v/r/.git/ %v, want %v: %q", got, tc.row, rows(cs))
			}
		})
	}
}

// R117 B hiding review SMALL 1: past the bound on folders looked through
// below hollow ones, the review is cut (a row at CutPath, never done), not
// only warned.
func TestR117bHidingHollowBoundIsACutRow(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	for i := range 4100 {
		if err := os.MkdirAll(f.abs(fmt.Sprintf("h/e%04d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cs := f.load()
	if fc := fileAt(cs, changeset.CutPath); fc == nil || fc.Status != changeset.Unreadable || !strings.Contains(details(fc), "not looked through") {
		t.Fatalf("no cut row past the bound: %q", rows(cs))
	}
}

// Below a hollow folder, not ignored, holding only ignored files and a
// .git git does not take for a repository: a row (git's listing of
// ignored paths names such a folder whole; it is not an ignored folder).
func TestR117bHidingStrayGitBesideIgnoredFilesBelowHollow(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "*.o\n")
	f.write("a.txt", "a\n")
	f.commit()
	f.write("h/w/fo/z.o", "o\n")
	f.write("h/w/fo/.git/payload.sh", "evil\n")
	if fileAt(f.load(), "h/w/fo/.git/") == nil {
		t.Fatal("no row at h/w/fo/.git/")
	}
}
