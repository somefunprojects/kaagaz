package gitsource

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// R117 B 3b review (last): the Converts batch a load asks for the files of
// an untracked folder (d5149277c): a raw name with a newline is answered.

func r117b3blastRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := testgit.Command(dir, args...)
		cmd.Env = testgit.Env("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.u16 working-tree-encoding=UTF-16\n"), 0o644)
	run("add", ".gitattributes")
	run("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "a")
	os.MkdirAll(filepath.Join(dir, "u"), 0o755)
	return dir
}

func TestR117b3blastConvertsNewlineName(t *testing.T) {
	dir := r117b3blastRepo(t)
	paths := []string{"u/a\nb.u16", "u/plain\nname.txt", "u/x.u16"}
	for _, p := range paths {
		if err := os.WriteFile(filepath.Join(dir, p), []byte("hi\n"), 0o644); err != nil {
			t.Skipf("file system refuses %q: %v", p, err)
		}
	}
	got, err := Git.Converts(context.Background(), dir, paths)
	if err != nil {
		t.Fatal(err)
	}
	want := []bool{true, false, true}
	for i := range paths {
		if got[i] != want[i] {
			t.Errorf("Converts(%q) = %v, want %v", paths[i], got[i], want[i])
		}
	}
}
