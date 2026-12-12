package changeset

// Review 5 of "nothing is hidden" after the hide4 fixes (088686a).
// Ruling B-a: .git is not reviewed content: never marked, never counted,
// no exit 1; one line says so, and changed hooks/config/info paths are
// named as a hint. Each test fails on the reviewed code.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// .git DECIDES WHAT IS EXAMINED: countTree, which decides whether a new
// directory tree is examined or made one KindUnexamined atom (unmarkable,
// every command exits 1), counts the files and bytes inside nested .git
// directories. A nested clone with three small source files and a large
// pack (a long history, a small tree: common) is not examined: its source
// files are not held and every command exits 1, because of .git bytes that
// ruling B-a says are not reviewed content and never make commands exit 1.
// The source files next to .git are well under the limit and must be held.
func TestZZReviewHide5NestedGitSizeMakesWorktreeFilesUnexamined(t *testing.T) {
	r := newRepoT(t)
	r.write("f.txt", "0\n")
	r.commit()
	// The agent clones a dependency into vendor/dep.
	dep := filepath.Join(r.dir, "vendor", "dep")
	os.MkdirAll(filepath.Join(dep, ".git", "objects", "pack"), 0o755)
	r.git("init", "-q", dep)
	os.WriteFile(filepath.Join(dep, ".git", "objects", "pack", "pack-1.pack"), make([]byte, 64<<10), 0o644)
	for _, n := range []string{"a.go", "b.go", "c.go"} {
		os.WriteFile(filepath.Join(dep, n), []byte("package dep\n"), 0o644)
	}
	// Limits scaled down: the worktree files are 36 bytes, the pack 64 KiB.
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit, ExamineBytes: 16 << 10})
	if err != nil {
		t.Fatal(err)
	}
	// Since the ignored-one-line landing (amending R22.3; edited by its
	// builder) a nested repository the base and the index do not hold is
	// one change, never walked or counted: the .git's size decides nothing.
	for _, f := range cs.Files {
		for _, c := range f.Changes {
			if c.Kind == KindUnexamined && !(f.Path() == "vendor/dep/" && c.Detail == NestedRepoDetail) {
				t.Errorf("%s: unexamined (%s): the tree's worktree files are 36 bytes; only its .git is over the limit:\n%s", f.Path(), c.Detail, dump(cs))
			}
		}
	}
	if !nestedRow(cs, "vendor/dep/") {
		t.Errorf("vendor/dep/ is not one row:\n%s", dump(cs))
	}
}
