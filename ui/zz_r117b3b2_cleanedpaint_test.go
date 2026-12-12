package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// R117 B 3b step 5 review (Opus 5.5, reviewer): paint on git's cleaned
// side when the file also has a real edit.

// zzR117b3b2Marks is r117bPaintMarks without its "git calls it clean"
// premise: the tab's change marks of name, once settled, with git's
// status of it logged.
func zzR117b3b2Marks(t *testing.T, base, disk map[string]string, config []string, name string) string {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	head, err := NewScratchWorkspace(root, base)
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := testgit.Command(root, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	for i := 0; i+1 < len(config); i += 2 {
		git("config", config[i], config[i+1])
	}
	for p, s := range disk {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("read-tree", "HEAD")
	git("update-index", "-q", "--refresh")
	t.Logf("git status: %q; git diff:\n%s", git("status", "--porcelain"), git("diff"))
	l, err := OpenLoop(LoopOptions{Root: root, Base: head, StateDir: filepath.Join(dir, "state"), Open: name, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.settle()
	return chgMarked(l.W)
}

// A file under a filter driver (LFS-style: the blob is the cleaned form,
// the disk the smudged one) with one real edit on line 4. git's cleaned
// side differs from the blob on that one line, and git diff shows that
// one line; the tab paints the whole file as added against the blob's
// cleaned text instead (the pointer's lines, here "P:" lines). The base
// on git's side is the blob smudged (git cat-file --filters, with
// GIT_LFS_SKIP_SMUDGE so nothing is fetched), or no marks with a plain
// word; never the cleaned blob against the smudged disk.
func TestZZR117b3b2FilteredFileWithEditPaintsOnlyTheEdit(t *testing.T) {
	body := chgLines(12, "\n")
	var blob strings.Builder
	for _, l := range body {
		blob.WriteString("P:" + l)
	}
	edited := strings.Replace(strings.Join(body, ""), "line 3\n", "line three\n", 1)
	got := zzR117b3b2Marks(t,
		map[string]string{".gitattributes": "*.dat filter=fake\n", "f.dat": blob.String(), "b.txt": "b\n"},
		map[string]string{"f.dat": edited},
		[]string{"filter.fake.clean", "sed s/^/P:/", "filter.fake.smudge", "sed s/^P://", "filter.fake.required", "true"},
		"f.dat")
	if got != "L4-L4" {
		t.Errorf("a filtered file with one edit on line 4 paints %q, want L4-L4", got)
	}
}
