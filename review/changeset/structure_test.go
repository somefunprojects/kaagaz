package changeset

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Tests of the structure introduced after review 2: verified objects, the
// walk as the truth, and classification that cannot remove anything.

// TestObjectsAreVerified overwrites a loose base object with another
// object's bytes, as an agent with write access to .git could. git returns
// the substituted bytes for the id; Load must refuse them.
func TestObjectsAreVerified(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a // base\n")
	r.commit()
	blob := strings.TrimSpace(r.git("rev-parse", "HEAD:a.go"))
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	fmt.Fprintf(w, "blob 19\x00package a // forged")
	w.Close()
	p := filepath.Join(r.dir, ".git", "objects", blob[:2], blob[2:])
	os.Chmod(p, 0o644)
	if err := os.WriteFile(p, z.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	r.write("a.go", "package a // edited\n")
	// Ruling R9: a blob of the base that cannot be read is a visible change
	// that cannot be reviewed, not a failure of the whole load (this test
	// expected a Load error before).
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	f := file(cs, "a.go")
	if f == nil || f.Status != Unreadable || !strings.Contains(f.Changes[0].Detail, "do not hash to its id") {
		t.Fatalf("a substituted object was accepted:\n%s", dump(cs))
	}
	if err := cs.Verify(); !errors.Is(err, ErrUnverifiable) {
		t.Fatalf("Verify: %v", err)
	}
	// The same for the commit itself: nothing to compare with, an error.
	head := strings.TrimSpace(r.git("rev-parse", "HEAD"))
	p = filepath.Join(r.dir, ".git", "objects", head[:2], head[2:])
	os.Chmod(p, 0o644)
	os.WriteFile(p, z.Bytes(), 0o644)
	if _, err := Load(context.Background(), r.dir, head, "", Options{Git: testGit}); err == nil || !strings.Contains(err.Error(), "do not hash to its id") {
		t.Fatalf("a substituted commit was accepted: %v", err)
	}
}

// TestTruncatedObjectFailsLoudly: an object whose content is shorter than
// its header declares stalls git's stream; Load must fail, not hang.
func TestTruncatedObjectFailsLoudly(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a // base\n")
	r.commit()
	blob := strings.TrimSpace(r.git("rev-parse", "HEAD:a.go"))
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	fmt.Fprintf(w, "blob 20\x00package a // forged") // 19 bytes
	w.Close()
	p := filepath.Join(r.dir, ".git", "objects", blob[:2], blob[2:])
	os.Chmod(p, 0o644)
	os.WriteFile(p, z.Bytes(), 0o644)
	r.write("a.go", "package a // edited\n")
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	f := file(cs, "a.go")
	if f == nil || f.Status != Unreadable {
		t.Fatalf("a truncated object was accepted:\n%s", dump(cs))
	}
	// Not hanging is shown by why it failed, not by a stopwatch: the
	// reader found the short content (ErrCorrupt). A read that stalled
	// would end only when the I/O guard or the load's budget gave up, and
	// say so instead.
	detail := f.Changes[0].Detail
	if !strings.Contains(detail, gitobj.ErrCorrupt.Error()) ||
		strings.Contains(detail, gitobj.ErrTimeout.Error()) || strings.Contains(detail, gitobj.ErrBudget.Error()) {
		t.Fatalf("a truncated object was refused for the wrong reason: %q", detail)
	}
}

// TestUnexaminedTree: a new tree over the limits is one change, not read,
// whose content is unknown; it must be listed, and the rest still verifies.
// A small new tree is always examined. (Since R104 an ignored tree is not
// examined at all, whatever its size: TestIgnoredOneLine; this tree is
// untracked, not ignored.)
func TestUnexaminedTree(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.commit()
	for i := range 30 {
		r.write(fmt.Sprintf("node_modules/m%d.js", i), "x\n")
	}
	r.write("small/x.go", "package small\n")
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit, ExamineFiles: 10})
	if err != nil {
		t.Fatal(err)
	}
	f := file(cs, "node_modules/")
	if f == nil || len(f.Changes) != 1 || f.Changes[0].Kind != KindUnexamined {
		t.Fatalf("node_modules/ is not one unexamined change:\n%s", dump(cs))
	}
	if !r2shown(cs, "small/x.go", "package small") {
		t.Fatalf("a small new tree was not examined:\n%s", dump(cs))
	}
	if err := cs.Verify(); err != nil {
		t.Fatal(err)
	}
}

// TestFsmonitorAndUntrackedCache: a repository whose fsmonitor hook says
// nothing changed, with an untracked cache in its index, cannot make an
// untracked file disappear from git's view: it is classified as added.
func TestFsmonitorAndUntrackedCache(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.write("d/old.go", "package d\n")
	r.commit()
	hook := filepath.Join(r.dir, ".git", "fsm.sh")
	os.WriteFile(hook, []byte("#!/bin/sh\nprintf 'tok\\0'\n"), 0o755)
	r.git("config", "core.untrackedCache", "true")
	r.git("update-index", "--untracked-cache")
	r.git("status", "--porcelain") // fill the untracked cache
	r.git("config", "core.fsmonitor", hook)
	r.git("config", "core.fsmonitorHookVersion", "2")
	r.write("d/new.go", "package d // new\n")
	cs := r.load("HEAD")
	if f := file(cs, "d/new.go"); f == nil || f.Status != Added {
		t.Fatalf("an untracked file hidden by fsmonitor and the untracked cache: %+v\n%s", f, dump(cs))
	}
}

// TestStatCacheGrace was removed with ruling R16: there is no stat cache
// any more (stat data is never evidence that a file is unchanged; see
// TestZZReview4_MmapDefeatsStatCache). TestStatCacheCannotBeFooled above
// stays: with Options.CacheFile ignored it holds trivially.

// TestVerifyDetectsMissingDiskChange: Verify rebuilds the directory; a
// change set missing one change fails it. (Before R104 this used two
// ignored files grouped in one change; ignored paths are now left out and
// named, so two new files stand in.)
func TestVerifyDetectsMissingDiskChange(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.commit()
	r.write("logs/x.log", "hidden\n")
	r.write("logs/y.log", "also hidden\n")
	cs := r.load("HEAD")
	if err := cs.Verify(); err != nil {
		t.Fatal(err)
	}
	if len(cs.Files) != 2 {
		t.Fatalf("logs/ is not two changes:\n%s", dump(cs))
	}
	cs.Files = cs.Files[:1]
	if err := cs.Verify(); err == nil {
		t.Fatal("Verify passed with a change on disk missing")
	}

	// The grouped row's case (no grouped rows since R104): one file change
	// holding two changes (its mode and its lines), one of them dropped.
	r.write("run.sh", "echo one\n")
	r.commit()
	os.Chmod(filepath.Join(r.dir, "run.sh"), 0o755)
	r.write("run.sh", "echo two\n")
	os.Chmod(filepath.Join(r.dir, "run.sh"), 0o755)
	cs = r.load("HEAD")
	if err := cs.Verify(); err != nil {
		t.Fatal(err)
	}
	f := file(cs, "run.sh")
	if f == nil || len(f.Changes) < 2 {
		t.Fatalf("run.sh is not one change of two (mode and lines):\n%s", dump(cs))
	}
	for i := range f.Changes {
		all := f.Changes
		f.Changes = slices.Delete(slices.Clone(all), i, i+1)
		if err := cs.Verify(); err == nil {
			t.Errorf("Verify passed with run.sh's %v change missing", all[i].Kind)
		}
		f.Changes = all
	}
}

// TestCoreWorktreeClassification: with core.worktree pointing elsewhere, the
// directory named is still the one git's view describes: an edit to a
// tracked file and a new untracked file are ordinary in-view changes, not
// changes outside the view.
func TestCoreWorktreeClassification(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.commit()
	other := filepath.Join(t.TempDir(), "other")
	r.git("worktree", "add", "-q", "--detach", other)
	r.git("config", "core.worktree", other)
	r.write("a.go", "package a // edited\n")
	r.write("b.go", "package a // new\n")
	cs := r.load("HEAD")
	if f := file(cs, "a.go"); f == nil || f.Status != Modified {
		t.Fatalf("an edit under core.worktree=elsewhere is not an in-view change:\n%s", dump(cs))
	}
	if f := file(cs, "b.go"); f == nil || f.Status != Added {
		t.Fatalf("a new file under core.worktree=elsewhere is not added in git's view:\n%s", dump(cs))
	}
}
