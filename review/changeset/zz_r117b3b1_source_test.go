package changeset_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B 3b step 1 review (fresh reviewer, Opus 5.5): git's list as the
// review's source, exact pairing by git's blob id, untracked folders
// expanded. Fixtures go through walkFix.load (the 3a seam, now git's list).

// git hash-object --stdin-paths unquotes a line that starts with '"' (C
// style), so the new file `"x"` is hashed as the tracked file `x`. Its id
// is then the deleted file's, and the two are paired as an exact rename
// although their bytes differ in every line.
func TestZZR117b3b1QuotedNameIsNotHashedAsAnotherFile(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("x", 30)
	f.write("old.txt", body)
	f.write("x", body) // same bytes as old.txt: the file `"x"` is hashed as this one
	f.commit()
	f.remove("old.txt")
	f.write(`"x"`, walkText("other", 30))
	wantRows(t, f.load(), "deleted old.txt", `added "x"`)
}

// The same unquoting on the save path: Refresh asks git's Hash whether a
// saved file still differs from its base blob. For the tracked `"q"` git
// hashes `q`, whose bytes are `"q"`'s base bytes, so the edit is taken
// for clean and its row disappears after the save.
func TestZZR117b3b1QuotedNameEditSurvivesSave(t *testing.T) {
	f := newWalkFix(t)
	f.write(`"q"`, "same\n")
	f.write("q", "same\n")
	f.commit()
	f.write(`"q"`, "edited by the agent\n")
	cs := f.load()
	wantRows(t, cs, `modified "q"`)
	wantRows(t, f.saveRows(cs, []string{`"q"`}), `modified "q"`)
}

// A folder git cannot open inside an untracked folder: git warns and lists
// nothing of it. The walk showed it as a row (unreadable); git's list
// must not drop it silently: some row names it.
func TestZZR117b3b1UnreadableFolderInUntrackedIsARow(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("u/ok.txt", "ok\n")
	f.write("u/locked/secret.txt", "s\n")
	if err := os.Chmod(f.abs("u/locked"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(f.abs("u/locked"), 0o755) })
	cs := f.load()
	for _, fc := range cs.Files {
		if strings.HasPrefix(fc.Path(), "u/locked") {
			return
		}
	}
	t.Fatalf("u/locked/ is no row: git's list %q (warnings %q)", rows(cs), cs.Warnings)
}

// KEEP: a nested repository inside an untracked folder is its own one
// row, beside the folder's files; its inside is not listed.
func TestZZR117b3b1NestedRepoInsideUntrackedFolder(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("pkg/x.go", "package pkg\n")
	f.write("pkg/inner/y.go", "package inner\n")
	inner := &walkFix{t: t, dir: f.abs("pkg/inner")}
	inner.git("init", "-q")
	cs := f.load()
	for _, fc := range cs.Files {
		if strings.HasPrefix(fc.Path(), "pkg/inner/y") {
			t.Fatalf("the nested repository is walked: %q", rows(cs))
		}
	}
	if fileAt(cs, "pkg/x.go") == nil || fileAt(cs, "pkg/inner/") == nil {
		t.Fatalf("rows %q, want pkg/x.go and pkg/inner/", rows(cs))
	}
}

// KEEP: an ignored file inside an untracked folder is no row, and is
// counted among the ignored.
func TestZZR117b3b1IgnoredFileInsideUntrackedFolder(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "*.log\n")
	f.commit()
	f.write("pkg/x.go", "package pkg\n")
	f.write("pkg/run.log", "noise\n")
	cs := f.load()
	wantRows(t, cs, "added pkg/x.go")
	if !slices.ContainsFunc(cs.Ignored, func(p changeset.IgnoredPath) bool { return p.Path == "pkg/run.log" }) {
		t.Fatalf("pkg/run.log not among the ignored: %+v", cs.Ignored)
	}
}

// KEEP: a paired file is not shown again in its untracked folder, and the
// folder's other files are.
func TestZZR117b3b1PairedFileNotRepeatedInFolder(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("m", 30)
	f.write("src/m.go", body)
	f.write("src/keep.go", "package src\n")
	f.commit()
	f.move("src/m.go", "newpkg/m.go")
	f.write("newpkg/n.go", "package newpkg\n")
	wantRows(t, f.load(), "renamed src/m.go -> newpkg/m.go 100%", "added newpkg/n.go")
}

// Determinism: many deleted and new files, several sharing ids and base
// names; ten loads of the same disk give the same rows in the same order.
func TestZZR117b3b1PairingIsDeterministic(t *testing.T) {
	f := newWalkFix(t)
	for i := range 6 {
		f.write(fmt.Sprintf("d%d/f.txt", i), walkText(fmt.Sprint(i%3), 30))
		f.write(fmt.Sprintf("d%d/keep", i), "k\n")
	}
	f.commit()
	for i := range 6 {
		f.remove(fmt.Sprintf("d%d/f.txt", i))
		f.write(fmt.Sprintf("n%d/f.txt", i), walkText(fmt.Sprint(i%3), 30))
	}
	first := rows(f.load())
	for range 9 {
		if got := rows(f.load()); !slices.Equal(got, first) {
			t.Fatalf("rows differ between loads:\n%q\n%q", first, got)
		}
	}
}

// A FIFO and a symlink among untracked files beside a deleted file (the
// hash step runs): the load ends, and neither is hashed as a file.
func TestZZR117b3b1SpecialFilesAmongHashedDoNotHang(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("p", 30)
	f.write("p.txt", body)
	f.write("keep.txt", "k\n")
	f.commit()
	f.move("p.txt", "new/p.txt")
	if err := syscall.Mkfifo(f.abs("new/pipe"), 0o644); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("p.txt", f.abs("new/link")); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	cs := f.load()
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("load took %v", d)
	}
	if fc := fileAt(cs, "new/p.txt"); fc == nil || fc.Status != changeset.Renamed {
		t.Fatalf("rows %q, want p.txt renamed to new/p.txt", rows(cs))
	}
}

// A newline in a name: git's Hash cannot take it; the load still lists it
// and pairs it by likeness, never by another file's id.
func TestZZR117b3b1NewlineNameIsListed(t *testing.T) {
	f := newWalkFix(t)
	body := walkText("nl", 30)
	f.write("nl.txt", body)
	f.write("keep.txt", "k\n")
	f.commit()
	f.move("nl.txt", "a\nb.txt")
	cs := f.load()
	if fileAt(cs, "a\nb.txt") == nil {
		t.Fatalf("rows %q, want a\\nb.txt listed", rows(cs))
	}
}
