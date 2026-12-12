package embed

// SMALL (review 3, lookup-why): embed/version.go:20-37 trusts vcs.revision
// whenever kaagaz is the main module. Go stamps the revision of the git
// repository that ENCLOSES the module directory, not of kaagaz: a kaagaz
// tree copied (no .git of its own: a tarball, a module-cache copy, a
// vendored subtree) into another repository and built there gets that
// other repository's commit, and "+dirty" describes that repository.
// Version then names a commit that is not kaagaz's, where the promise is
// "unknown" when the commit is not known.
//
// The test builds the real embed/version.go (copied as is) inside a module
// named github.com/somefunprojects/kaagaz that sits in a subdirectory of
// an outer git repository, and checks that Version does not answer the
// outer repository's HEAD.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func TestZZWhyReview3VersionNotTheEnclosingRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	src, err := os.ReadFile("version.go")
	if err != nil {
		t.Fatal(err)
	}
	outer := t.TempDir()
	run := func(dir string, name string, args ...string) string {
		t.Helper()
		c := exec.Command(name, args...)
		c.Dir = dir
		c.Env = testgit.Env("GIT_AUTHOR_NAME=x", "GIT_AUTHOR_EMAIL=x@x", "GIT_COMMITTER_NAME=x", "GIT_COMMITTER_EMAIL=x@x", "GOFLAGS=-trimpath -buildvcs=auto -mod=mod", "GOWORK=off")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	mod := filepath.Join(outer, "vendored", "kaagaz")
	write := func(rel, text string) {
		t.Helper()
		p := filepath.Join(mod, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module github.com/somefunprojects/kaagaz\n\ngo 1.22\n")
	write("embed/version.go", string(src))
	write("cmd/v/main.go", "package main\n\nimport (\n\t\"fmt\"\n\n\t\"github.com/somefunprojects/kaagaz/embed\"\n)\n\nfunc main() { fmt.Print(embed.Version()) }\n")
	run(outer, "git", "init", "-q")
	run(outer, "git", "add", "-A")
	run(outer, "git", "commit", "-q", "-m", "a host repository with a copy of kaagaz in it")
	head := run(outer, "git", "rev-parse", "HEAD")
	bin := filepath.Join(t.TempDir(), "v")
	run(mod, "go", "build", "-o", bin, "./cmd/v")
	got := run(mod, bin)
	if strings.HasPrefix(got, head) {
		t.Fatalf("Version() = %q: the enclosing host repository's commit, not kaagaz's (kaagaz's commit is not known here: want \"unknown\")", got)
	}
}
