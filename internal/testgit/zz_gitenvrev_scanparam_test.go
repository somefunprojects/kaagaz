package testgit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Reviewer (gitenv), SMALL: the guard scan recognises git by the binary
// expression at the exec call (a "git" literal, or a variable named git,
// gitPath, ...). A small run helper whose binary is an ordinary parameter,
// or an argv slice, hides the git literal from it, and the package has no
// testgit import, so no TestMain is asked for either. No file in the tree
// does this today; the guard's promise ("fails any package that spawns git
// without the helper") does not hold for it.
func TestZZGitenvRevScanSeesGitThroughARunHelper(t *testing.T) {
	cases := map[string]string{
		"param": `package p
import ("os/exec"; "testing")
func run(t *testing.T, name string, args ...string) { _ = exec.Command(name, args...).Run() }
func TestA(t *testing.T) { run(t, "git", "init", "-q", t.TempDir()) }
`,
		"argv": `package p
import ("os/exec"; "testing")
func TestA(t *testing.T) {
	argv := []string{"git", "init", "-q", t.TempDir()}
	_ = exec.Command(argv[0], argv[1:]...).Run()
}
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			p := filepath.Join(root, "pkg", "a_test.go")
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := scanRepo(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) == 0 {
				t.Fatalf("scan found nothing for a git spawn through a run helper (%s)", name)
			}
			t.Logf("findings: %s", strings.Join(got, "; "))
		})
	}
}
