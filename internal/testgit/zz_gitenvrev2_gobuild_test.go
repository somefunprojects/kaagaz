package testgit

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Round-2 review (gitenv). The dynamic-exec backstop treats "go" as a known
// non-git binary, so a package whose tests run `go build` of a main package
// needs no ClearInherited. But go build stamps VCS data by running git
// (status --porcelain, log -1, ...) with the inherited environment, from the
// repository holding the module. In a checkout with a .git directory (the
// shared main checkout; worktrees with a .git file are skipped by go), an
// inherited GIT_DIR picks the repository go reads. Seen by hand on the main
// checkout: GIT_DIR=<scratch>/.git go build ./testrig/fakeacp ran
// `git status --porcelain` and stamped vcs.revision = the scratch HEAD.
// git status may also refresh (write) that repository's index.

// The mechanism, on scratch repositories only: go build's VCS stamp follows
// an inherited GIT_DIR.
func TestZZGitenvRev2GoBuildFollowsInheritedGitDir(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go")
	}
	mod := t.TempDir()
	victim := t.TempDir()
	for _, d := range []string{mod, victim} {
		runProofGit(t, d, "init", "-q", "-b", "main")
	}
	if err := os.WriteFile(filepath.Join(mod, "go.mod"), []byte("module zzstamp\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runProofGit(t, mod, "add", ".")
	runProofGit(t, mod, "commit", "-q", "-m", "mod")
	if err := os.WriteFile(filepath.Join(victim, "v.txt"), []byte("v\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runProofGit(t, victim, "add", ".")
	runProofGit(t, victim, "commit", "-q", "-m", "victim")
	victimHead := strings.TrimSpace(runProofGit(t, victim, "rev-parse", "HEAD"))

	bin := filepath.Join(t.TempDir(), "zzstamp")
	cmd := exec.Command(goBin, "build", "-o", bin, ".")
	cmd.Dir = mod
	cmd.Env = append(cleanProofGitEnv(), "GIT_DIR="+filepath.Join(victim, ".git"), "GOFLAGS=-buildvcs=auto", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	out, err := exec.Command(goBin, "version", "-m", bin).Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "vcs.revision="+victimHead) {
		t.Fatalf("go build under an inherited GIT_DIR ran git against that repository (stamped its HEAD %s); a test that runs go build without ClearInherited is steered:\n%s", victimHead, out)
	}
}

// Every package whose tests run `go build`/`go run`/`go install` calls
// testgit.ClearInherited in TestMain.
func TestZZGitenvRev2GoBuildTestsClearGitEnv(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	builds := map[string]string{} // dir -> first file
	clears := map[string]bool{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			n := d.Name()
			if p != root && (n == "refs" || n == "notes" || n == "testdata" || n == "vendor" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		dir := filepath.ToSlash(filepath.Dir(rel))
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		_, _, _, _, hasClear, _ := scanGoFile(fset, af, rel)
		if hasClear {
			clears[dir] = true
		}
		b, _ := os.ReadFile(p)
		for _, sub := range []string{"build", "run", "install"} {
			if strings.Contains(string(b), `exec.Command("go", `+strconv.Quote(sub)) {
				if _, ok := builds[dir]; !ok {
					builds[dir] = filepath.ToSlash(rel)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir, file := range builds {
		if !clears[dir] {
			t.Errorf("package %s: %s runs go build (which runs git for its VCS stamp) without testgit.ClearInherited in TestMain", dir, file)
		}
	}
}
