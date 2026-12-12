// Restates view/zz_rwf3_answer_test.go (cherry-picked 0cd7e3ef3),
// removed: its premise read Document.awayOver, deleted (it decided
// nothing). The premise reads only that the tab has no base, so its
// answer only creates (no answer writes over a file that exists).
// The tests are otherwise unchanged; only their names say restated.

package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Third re-check of rule W (998f3a93d), open
// question (a): fix 1 lets a no-base tab's answer write over what is at
// the path when its question "named a file at the path". What the question
// named is kept as one bit (Document.awayOver, since deleted), not as the thing named.

// rwf3NewTabAskedAboutX: a new file's tab (no base, its folder held), text
// typed; a file X appears at the name; cmd-S once. The exclusive create
// is refused and the person is asked, the question naming something at
// the path (now: no file in the question record).
func rwf3rNewTabAskedAboutX(t *testing.T) (d *Document, top, p string) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p = filepath.Join(dir, "new.go")
	d, _ = slOpen(t, p)
	r39Type(t, d, "", "mine\n")
	writeAside(t, p, "X\n")
	d.Save(false)
	d.WaitSave()
	if !d.DiskConflict() || readFile(t, p) != "X\n" {
		sv, why := d.Status()
		t.Fatalf("premise: cmd-S #1 asks and writes nothing: (%v, %q)", sv, why)
	}
	d.mu.Lock()
	base := d.base.ok
	d.mu.Unlock()
	if base {
		t.Fatalf("premise: a no-base tab asked: base.ok=%v", base)
	}
	return d, top, p
}

// The person is asked about X. Before they answer, X is replaced by Y
// (another program's rename over it: a formatter, a checkout). No look
// has run; the question on screen is the one raised with X there. The
// answer reads the path as it is now and writes over Y: a tab with no
// base wrote over a file it never read and was never asked about. The
// answer is tied to nothing of X (no hash, no inode): only "something was
// there".
func TestRuleWRestatedRWF3AnswerAboutXWritesOverYPutThereSince(t *testing.T) {
	d, top, p := rwf3rNewTabAskedAboutX(t)
	tmp := filepath.Join(top, "y.tmp")
	writeAside(t, tmp, "Y, put there after the question\n")
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	_, asked := d.Status()

	d.Save(false) // the answer, to the question about X
	d.WaitSave()
	if got := readFile(t, p); got != "Y, put there after the question\n" {
		t.Fatalf("a tab with no base wrote over Y (%q), which it never read, answering a question raised when X was there: %q", got, asked)
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("Y is not asked about: (%v, %q)", sv, why)
	}
}

// The same question; before the answer X is replaced by a symbolic link
// to a file in another folder. The first cmd-S (an exclusive create) would
// never follow a link at the name; the answer does, and writes the other
// folder's file, which the question never named.
func TestRuleWRestatedRWF3AnswerAboutXWritesThroughALinkPutAtTheName(t *testing.T) {
	d, top, p := rwf3rNewTabAskedAboutX(t)
	other := filepath.Join(top, "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(other, "theirs.go")
	writeAside(t, target, "theirs, in another folder\n")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	_, asked := d.Status()

	d.Save(false) // the answer, to the question about X
	d.WaitSave()
	if got := readFile(t, target); got != "theirs, in another folder\n" {
		t.Fatalf("the answer wrote %s (%q) through a link put at the name; the question, raised when a plain file was there, said: %q", target, got, asked)
	}
	if fi, err := os.Lstat(p); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link at the name was replaced: %v %v", fi, err)
	}
}

// The other arm of fix 1: the question said only "the folder was removed"
// (awayOver false), so the answer is "still an exclusive create; anything
// there now asks". Before the answer the folder is back and the name is a
// dangling link into another folder. The store's exclusive create never
// follows a link at the name (Local.Replace: resolveHow(..., false)); the
// answer's read does, and holds the link's folder, so the create lands
// there: a file made in a folder the question never named, with a link at
// the path that nobody was asked about.
func TestRuleWRestatedRWF3ExclusiveAnswerFollowsADanglingLinkAtTheName(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	p := filepath.Join(dir, "new.go")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	d, _ := slOpen(t, p)
	r39Type(t, d, "", "mine\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	d.Save(false)
	d.WaitSave()
	_, why := d.Status()
	if !d.DiskConflict() || !strings.Contains(why, "removed or replaced") {
		t.Fatalf("premise: cmd-S #1 asks about the removed folder: %q", why)
	}
	other := filepath.Join(top, "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(other, "made.go")
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}

	d.Save(false) // the answer: an exclusive create
	d.WaitSave()
	if got, err := os.ReadFile(target); err == nil {
		sv, why := d.Status()
		t.Fatalf("the exclusive answer followed the link at the name and made %s (%q); (%v, %q)", target, got, sv, why)
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("the link at the name is not asked about: (%v, %q)", sv, why)
	}
}
