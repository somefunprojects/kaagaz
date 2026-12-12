package reviewdoc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
)

// Cross-family round-3 review of 43bed4378 (R117 nested fixes).
// All tests run on the production git path (Options.Git = gitsource.Git,
// BaseBlobs = gitguard.Blobs).

func xfamR3InitRepo(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	zzHidGit(t, dir, "init", "-q")
	zzHidGit(t, dir, "config", "user.email", "t@example.com")
	zzHidGit(t, dir, "config", "user.name", "t")
	for rel, body := range files {
		zzHidWrite(t, dir, rel, body)
		zzHidGit(t, dir, "add", rel)
	}
	zzHidGit(t, dir, "commit", "-q", "-m", "init")
}

// xfamR3SuperWithSub creates a repository with a committed submodule added via
// `git submodule add` at subPath (so .git/modules/<subPath> holds its store).
func xfamR3SuperWithSub(t *testing.T, subPath string, subFiles map[string]string) (dir, base string) {
	t.Helper()
	upstream := t.TempDir()
	xfamR3InitRepo(t, upstream, subFiles)

	dir = t.TempDir()
	zzHidGit(t, dir, "init", "-q")
	zzHidGit(t, dir, "config", "user.email", "t@example.com")
	zzHidGit(t, dir, "config", "user.name", "t")
	zzHidWrite(t, dir, "a.txt", "a\n")
	zzHidGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", upstream, subPath)
	zzHidGit(t, dir, "add", "a.txt", ".gitmodules", subPath)
	zzHidGit(t, dir, "commit", "-q", "-m", "base")
	base = strings.TrimSpace(zzHidGit(t, dir, "rev-parse", "HEAD"))
	return dir, base
}

func xfamR3LoadDoc(t *testing.T, dir, base string) *Doc {
	t.Helper()
	cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{
		Git:       gitsource.Git,
		BaseBlobs: gitguard.Blobs,
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Build(build(t, gounits.Split(cs)), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestZZXfamR3GitRmCachedSubmoduleInSubdirReportsDone (BIG):
// Staging the removal of a committed submodule inside a subdirectory
// (`git rm --cached a/sub`, folder and .git left on disk — or replacing a
// removed top-level submodule with `sub/nested/`) puts the nested repo inside a
// WorkFolder row's Files slice rather than a top-level WorkNested row.
// fromgit.go's listedBelow does not ignore folder entries in WorkFolder.Files
// (suppressing "submodule, removed: not shown") and case WorkFolder writes
// NestedRepoDetail without checking bsrc.gitlinks -> Done()==true.
func TestZZXfamR3GitRmCachedSubmoduleInSubdirReportsDone(t *testing.T) {
	t.Run("subdir_rm_cached", func(t *testing.T) {
		dir, base := xfamR3SuperWithSub(t, "a/sub", map[string]string{
			"f.go": "package sub\n\nfunc Sub() int { return 1 }\n",
		})
		zzHidGit(t, dir, "rm", "--cached", "a/sub")

		out := zzHidGit(t, dir, "status", "--porcelain", "-uall")
		if !strings.Contains(out, "D  a/sub\n") {
			t.Fatalf("premise: expected staged gitlink deletion of a/sub, got %q", out)
		}

		d := xfamR3LoadDoc(t, dir, base)
		p := d.Progress()
		if p.Total == 0 || p.Done() {
			t.Errorf("git rm --cached a/sub hidden behind NotExamined: Progress=%+v Done=%v String=%q",
				p, p.Done(), p.String())
		}
	})

	t.Run("nested_inside_removed_sub", func(t *testing.T) {
		dir, base := xfamR3SuperWithSub(t, "sub", map[string]string{
			"f.go": "package sub\n",
		})
		zzHidGit(t, dir, "rm", "--cached", "sub")
		if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
			t.Fatal(err)
		}
		xfamR3InitRepo(t, filepath.Join(dir, "sub", "nested"), map[string]string{"n.go": "package nested\n"})

		d := xfamR3LoadDoc(t, dir, base)
		p := d.Progress()
		if p.Total == 0 || p.Done() {
			t.Errorf("git rm --cached sub with sub/nested/ hidden behind NotExamined: Progress=%+v Done=%v String=%q",
				p, p.Done(), p.String())
		}
	})
}

// TestZZXfamR3NestedSubmoduleParentRemovedReportsDone (BIG):
// Base has submodule sub containing a nested submodule sub/inner (so
// bsrc.gitlinks holds both "sub" and "sub/inner"). Removing sub (`git rm
// --cached sub`), deleting sub/.git and sub/.gitmodules, and staging
// sub/readme.txt leaves `D sub`, `A sub/readme.txt`, `?? sub/inner/` in git
// status, yet fromgit.go drops WorkNested "sub/inner/" via bsrc.gitlinks and
// suppresses "sub/" via listedBelow -> zero items and Done()==true.
func TestZZXfamR3NestedSubmoduleParentRemovedReportsDone(t *testing.T) {
	innerUp := t.TempDir()
	xfamR3InitRepo(t, innerUp, map[string]string{"in.go": "package inner\n"})

	subUp := t.TempDir()
	xfamR3InitRepo(t, subUp, map[string]string{"readme.txt": "r\n"})
	zzHidGit(t, subUp, "-c", "protocol.file.allow=always", "submodule", "add", "-q", innerUp, "inner")
	zzHidGit(t, subUp, "add", ".gitmodules", "inner")
	zzHidGit(t, subUp, "commit", "-q", "-m", "add inner")

	dir := t.TempDir()
	zzHidGit(t, dir, "init", "-q")
	zzHidGit(t, dir, "config", "user.email", "t@example.com")
	zzHidGit(t, dir, "config", "user.name", "t")
	zzHidWrite(t, dir, "a.txt", "a\n")
	zzHidGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", subUp, "sub")
	zzHidGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive", "-q")
	zzHidGit(t, dir, "add", "a.txt", ".gitmodules", "sub")
	zzHidGit(t, dir, "commit", "-q", "-m", "base")
	base := strings.TrimSpace(zzHidGit(t, dir, "rev-parse", "HEAD"))

	zzHidGit(t, dir, "rm", "--cached", "sub")
	if err := os.Remove(filepath.Join(dir, "sub", ".git")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "sub", ".gitmodules")); err != nil {
		t.Fatal(err)
	}
	zzHidGit(t, dir, "add", "sub/readme.txt")

	out := zzHidGit(t, dir, "status", "--porcelain")
	if !strings.Contains(out, "D  sub\n") || !strings.Contains(out, "?? sub/inner/") {
		t.Fatalf("premise: unexpected git status %q", out)
	}

	d := xfamR3LoadDoc(t, dir, base)
	p := d.Progress()
	if p.Total == 0 || p.Done() {
		t.Errorf("removing parent submodule sub dropped sub/inner/ and reported Done: items=%d Progress=%+v Done=%v String=%q",
			len(d.Items), p, p.Done(), p.String())
	}
}

// TestZZXfamR3SubmoduleReplacedByPlainFolderHidesRemoval (BIG):
// Replacing a committed submodule sub (holding sub/old.go and sub/kept.go) with
// a plain folder suppresses "submodule, removed: not shown" because listedBelow
// is true, while w.m.Entries still retains the base-expanded submodule files.
// In staged_kept_only (sub/old.go deleted, sub/kept.go staged in outer repo),
// the review shows zero items and reports Done()==true; in with_new_file, only
// sub/new.go is shown and ticking it makes Done()==true while sub/old.go and
// sub/kept.go deletions are completely hidden.
func TestZZXfamR3SubmoduleReplacedByPlainFolderHidesRemoval(t *testing.T) {
	t.Run("staged_kept_only_reports_done", func(t *testing.T) {
		dir, base := xfamR3SuperWithSub(t, "sub", map[string]string{
			"old.go":  "package sub\n\nfunc Old() int { return 1 }\n",
			"kept.go": "package sub\n\nfunc Kept() int { return 2 }\n",
		})
		zzHidGit(t, dir, "rm", "--cached", "sub")
		if err := os.Remove(filepath.Join(dir, "sub", ".git")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, "sub", "old.go")); err != nil {
			t.Fatal(err)
		}
		zzHidGit(t, dir, "add", "sub/kept.go")

		out := zzHidGit(t, dir, "status", "--porcelain")
		if !strings.Contains(out, "D  sub\n") || !strings.Contains(out, "A  sub/kept.go") {
			t.Fatalf("premise: unexpected git status %q", out)
		}

		d := xfamR3LoadDoc(t, dir, base)
		p := d.Progress()
		if p.Total == 0 || p.Done() {
			t.Errorf("submodule sub replaced by plain folder (sub/old.go deleted, sub/kept.go staged) reported Done: items=%d Progress=%+v Done=%v",
				len(d.Items), p, p.Done())
		}
	})

	t.Run("with_new_file_hides_deleted_files", func(t *testing.T) {
		dir, base := xfamR3SuperWithSub(t, "sub", map[string]string{
			"old.go":  "package sub\n\nfunc Old() int { return 1 }\n",
			"kept.go": "package sub\n\nfunc Kept() int { return 2 }\n",
		})
		zzHidGit(t, dir, "rm", "--cached", "sub")
		if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
			t.Fatal(err)
		}
		zzHidWrite(t, dir, "sub/new.go", "package sub\n\nfunc New() int { return 3 }\n")

		d := xfamR3LoadDoc(t, dir, base)
		var sawRemovedOrDeleted bool
		for _, it := range d.Items {
			if it.OldPath == "sub/" || it.OldPath == "sub/old.go" || it.OldPath == "sub/kept.go" {
				sawRemovedOrDeleted = true
			}
		}
		if !sawRemovedOrDeleted {
			t.Errorf("replacing submodule sub with plain folder holding sub/new.go hid both sub/'s removal and deletion of sub/old.go & sub/kept.go (items=%d)", len(d.Items))
		}
	})
}

// TestZZXfamR3SubmoduleMovedAndReplacedByNestedRepoDropsNestedRow (SMALL):
// After `git mv sub sub2` and creating a new untracked nested repo at `sub/`,
// gitsource emits WorkSubmodule{Path:"sub2"} (no WorkDeleted for "sub") and
// WorkNested{Path:"sub/"}. fromgit.go's `if bsrc.gitlinks["sub"] { continue }`
// then drops the nested-repo row for "sub/" completely, leaving zero row for it.
func TestZZXfamR3SubmoduleMovedAndReplacedByNestedRepoDropsNestedRow(t *testing.T) {
	dir, base := xfamR3SuperWithSub(t, "sub", map[string]string{"f.go": "package sub\n"})
	zzHidGit(t, dir, "mv", "sub", "sub2")
	xfamR3InitRepo(t, filepath.Join(dir, "sub"), map[string]string{"new.go": "package newsub\n"})

	out := zzHidGit(t, dir, "status", "--porcelain")
	if !strings.Contains(out, "?? sub/") {
		t.Fatalf("premise: expected untracked nested repo at sub/, got %q", out)
	}

	d := xfamR3LoadDoc(t, dir, base)
	var sawSub bool
	for _, it := range d.Items {
		if it.NewPath == "sub/" || it.OldPath == "sub/" {
			sawSub = true
		}
	}
	if !sawSub {
		t.Errorf("after git mv sub sub2 + new nested repo at sub/, sub/ was dropped completely (no row, NotExamined=%d)", d.Progress().NotExamined)
	}
}

// TestZZXfamR3SubmoduleReplacedByPlainFileHidesFile (SMALL):
// Replacing a committed submodule sub with a regular file sub (staged, unstaged,
// or after `git rm --cached sub`) is routed to WorkSubmodule because
// Row.Submodule() checks OldMode == 0o160000. fromgit never reads the file,
// hiding its content and showing a misleading "submodule, at another commit
// than the base's: not shown" row instead.
func TestZZXfamR3SubmoduleReplacedByPlainFileHidesFile(t *testing.T) {
	for _, mode := range []string{"rm_cached_untracked", "unstaged", "staged_add"} {
		t.Run(mode, func(t *testing.T) {
			dir, base := xfamR3SuperWithSub(t, "sub", map[string]string{"old.go": "package sub\n"})
			if mode == "rm_cached_untracked" {
				zzHidGit(t, dir, "rm", "--cached", "sub")
			}
			if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
				t.Fatal(err)
			}
			zzHidWrite(t, dir, "sub", "plain file content\n")
			if mode == "staged_add" {
				zzHidGit(t, dir, "add", "sub")
			}

			d := xfamR3LoadDoc(t, dir, base)
			var sawFile bool
			for _, it := range d.Items {
				if it.NewPath == "sub" {
					sawFile = true
				}
			}
			if !sawFile {
				t.Errorf("%s: regular file replacing submodule sub is completely hidden (no item with NewPath=%q)", mode, "sub")
			}
		})
	}
}
