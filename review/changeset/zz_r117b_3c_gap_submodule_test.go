package changeset_test

// R117 B 3c gap evidence: the walk-path submodule tests
// (TestZZReview3Oracle_SubmoduleDirRemoved,
// TestZZReview3Oracle_SubmoduleFilesInOuterIndex, TestDirtyNestedRepository)
// through the production load (walkFix.load: git's list). A submodule is
// one row there (review/DECISIONS.md "R117 B piece 3b"; R107: a directory
// with its own .git is one row, never walked), so each test asserts what
// the person needs from that one row, and that the change set is
// consistent (Verify).

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// subFix is a walkFix whose HEAD records "sub" as an embedded clone
// (a gitlink) of a repository with s1.txt and s2.txt; with real, also
// "sub2" by git submodule add (.gitmodules, a .git file).
func submoduleGapFix(t *testing.T, real bool) *walkFix {
	t.Helper()
	f := newWalkFix(t)
	src := filepath.Join(t.TempDir(), "subsrc")
	f.git("init", "-q", "-b", "main", src)
	s := &walkFix{t: t, dir: src}
	s.git("config", "user.name", "t")
	s.git("config", "user.email", "t@example.com")
	s.git("config", "commit.gpgSign", "false")
	s.write("s1.txt", "one\n")
	s.write("s2.txt", "two\n")
	s.commit()
	f.write("a.txt", "a\n")
	f.git("clone", "-q", src, "sub")
	f.commit()
	if real {
		f.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", src, "sub2")
		f.git("commit", "-q", "-m", "with a real submodule")
	}
	for _, p := range map[bool][]string{false: {"sub"}, true: {"sub", "sub2"}}[real] {
		if out := f.git("ls-tree", "HEAD", p); !strings.HasPrefix(out, "160000 commit") {
			t.Fatalf("%s is not a gitlink: %q", p, out)
		}
	}
	return f
}

func submoduleGapDump(cs *changeset.ChangeSet) string {
	var b strings.Builder
	for _, fc := range cs.Files {
		b.WriteString(row(fc) + " old=" + fc.Old.Mode.String() + " new=" + fc.New.Mode.String() + " labels=" + strings.Join(fc.Labels, ",") + " :: ")
		for _, c := range fc.Changes {
			b.WriteString(c.Kind.String() + " " + c.Path + " (" + c.Detail + "); ")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func submoduleGapWalk(f *walkFix) string {
	cs, err := changeset.Load(context.Background(), f.dir, "HEAD", "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		return "walk: " + err.Error()
	}
	return submoduleGapDump(cs)
}

// The base records a submodule; its whole folder is removed from disk.
// git status says " D sub". The person must see sub removed, and the
// change set must be consistent.
func TestZZR117b3cGapSubmoduleDirRemoved(t *testing.T) {
	for _, tc := range []struct {
		name string
		real bool
		sub  string
	}{{"embedded", false, "sub"}, {"submodule-add", true, "sub2"}} {
		t.Run(tc.name, func(t *testing.T) {
			f := submoduleGapFix(t, tc.real)
			f.remove(tc.sub)
			t.Logf("git status --porcelain: %q", f.git("status", "--porcelain"))
			t.Logf("the walk:\n%s", submoduleGapWalk(f))
			cs := f.load()
			t.Logf("git's list:\n%s", submoduleGapDump(cs))
			fc := fileAt(cs, tc.sub+"/")
			if fc == nil {
				fc = fileAt(cs, tc.sub)
			}
			// An embedded clone takes its object store with it: its files
			// are unknown, and the walk said so too (an unreadable row,
			// which Verify reports as unverifiable). A real submodule's
			// store stays in .git/modules: a deleted row.
			switch {
			case fc == nil:
				t.Errorf("%s removed: no row", tc.sub)
			case !tc.real && fc.Status != changeset.Unreadable && fc.Status != changeset.Deleted:
				t.Errorf("%s removed: row %s", tc.sub, row(fc))
			case tc.real && fc.Status != changeset.Deleted:
				t.Errorf("%s removed: row %s, want deleted", tc.sub, row(fc))
			}
			if err := cs.Verify(); err != nil && !(fc != nil && fc.Status == changeset.Unreadable && errors.Is(err, changeset.ErrUnverifiable)) {
				t.Errorf("Verify: %v", err)
			}
		})
	}
}

// The base records a submodule; the outer index tracks its files directly
// instead (git rm --cached sub; git add sub/s1.txt sub/s2.txt with
// sub/.git moved away, then put back), s1.txt edited. The next commit
// removes the gitlink and adds two files: the person must see that, with
// s1.txt's content, and the change set must be consistent.
func TestZZR117b3cGapSubmoduleFilesInOuterIndex(t *testing.T) {
	f := submoduleGapFix(t, false)
	f.move("sub/.git", "sub/.git-away")
	f.write("sub/s1.txt", "one\nedited\n")
	f.git("rm", "-q", "--cached", "sub")
	f.git("add", "sub/s1.txt", "sub/s2.txt")
	f.move("sub/.git-away", "sub/.git")
	if out := f.git("ls-files", "-s", "sub/s1.txt"); !strings.HasPrefix(out, "100644") {
		t.Fatalf("setup: sub/s1.txt is not in the outer index: %q", out)
	}
	t.Logf("git status --porcelain: %q", f.git("status", "--porcelain"))
	t.Logf("git diff HEAD --name-status: %q", f.git("diff", "HEAD", "--name-status"))
	t.Logf("the walk:\n%s", submoduleGapWalk(f))
	if wl, err := gitsource.Git.List(context.Background(), f.dir, strings.TrimSpace(f.git("rev-parse", "HEAD")), false); err == nil {
		t.Logf("git's rows: %+v", wl.Rows)
	}
	cs := f.load()
	t.Logf("git's list:\n%s", submoduleGapDump(cs))
	// git lists sub/s1.txt and sub/s2.txt as added (git status "A");
	// the load puts the removed submodule's atom at sub/, which covers
	// every path below it (load.go finish: covered), so both rows are
	// dropped. Want: the edited file shown (added, or modified against
	// the submodule's files as the walk showed it).
	s1 := fileAt(cs, "sub/s1.txt")
	if s1 == nil || (s1.Status != changeset.Added && s1.Status != changeset.Modified) || !strings.Contains(string(s1.New.Data), "edited") {
		t.Errorf("sub/s1.txt (tracked by the outer index, edited; the next commit adds it): not shown")
	}
	if err := cs.Verify(); err != nil {
		t.Errorf("Verify: %v", err)
	}
}

// TestDirtyNestedRepository's fixture: a nested repository recorded as a
// gitlink, a file edited inside it. The walk showed sub/s.go modified with
// hunks (R22); git's list shows one row (R107, review/DECISIONS.md "R117 B
// piece 3b": a submodule is one row, never read inside). The person must
// see that sub's content changed, and the change set must be consistent.
func TestZZR117b3cGapSubmoduleDirtyIsOneRow(t *testing.T) {
	f := newWalkFix(t)
	sub := &walkFix{t: t, dir: f.abs("sub")}
	f.git("init", "-q", "-b", "main", "sub")
	sub.git("config", "user.name", "t")
	sub.git("config", "user.email", "t@example.com")
	sub.git("config", "commit.gpgSign", "false")
	sub.write("s.go", "package s\n")
	sub.commit()
	f.commit()
	sub.write("s.go", "package s // edited inside the submodule\n")
	t.Logf("git status --porcelain: %q", f.git("status", "--porcelain"))
	t.Logf("the walk:\n%s", submoduleGapWalk(f))
	cs := f.load()
	t.Logf("git's list:\n%s", submoduleGapDump(cs))
	said := false
	for _, fc := range cs.Files {
		if strings.HasPrefix(fc.Path(), "sub") && strings.Contains(details(fc), "modified content") {
			said = true
		}
	}
	if !said {
		t.Errorf("the edit inside sub is said nowhere")
	}
	if err := cs.Verify(); err != nil {
		t.Errorf("Verify: %v", err)
	}
}
