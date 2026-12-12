package testgit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Review gitenv4: the TestMain scan (scanRepo) credits a package with
// ClearInherited from any *_test.go file in its directory, whether or not the
// go tool compiles that file into the test binary. A TestMain that the build
// leaves out (GOOS-suffixed file name, a //go:build line that excludes this
// platform, a file name starting with "_" or ".") passes the scan while `go
// test` on this machine runs the package with inherited GIT_* untouched.
// No package in the repo does this today (checked with go list for darwin,
// linux, windows, race, giosurface_display, giosurface_hidden and
// giosurface_xtest in all five modules); the scan just would not notice.
//
// Separately, the shell scan accepts any mention of "internal/gitenv.sh",
// including a comment, as sourcing it.
//
// The promise: the scan flags a test package whose compiled test files have no
// TestMain calling ClearInherited first, and a shell script that runs git
// without sourcing gitenv.sh.
func TestZZGitenvRev4ScanIgnoresExcludedTestMain(t *testing.T) {
	const plain = `package p
import "testing"
func TestA(t *testing.T) {}
`
	const tm = `package p
import ("os"; "testing"; "github.com/somefunprojects/kaagaz/internal/testgit")
func TestMain(m *testing.M) { testgit.ClearInherited(); os.Exit(m.Run()) }
`
	cases := []struct {
		name  string
		files map[string]string
	}{
		{"GOOS file name the build skips", map[string]string{
			"pkg/a_test.go":                 plain,
			"pkg/gitenv_main_plan9_test.go": tm,
		}},
		{"go:build ignore", map[string]string{
			"pkg/a_test.go":           plain,
			"pkg/gitenv_main_test.go": "//go:build ignore\n\n" + tm,
		}},
		{"underscore file name go ignores", map[string]string{
			"pkg/a_test.go":            plain,
			"pkg/_gitenv_main_test.go": tm,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scanTree(t, tc.files)
			if !strings.Contains(strings.Join(got, "\n"), "without calling testgit.ClearInherited() first in TestMain") {
				t.Errorf("scan passed a package whose only TestMain is not compiled; findings: %q", got)
			}
		})
	}
}

func TestZZGitenvRev4ScanCommentIsNotSourcing(t *testing.T) {
	got := scanTree(t, map[string]string{
		"scripts/tool": "#!/bin/bash\n# like scripts/internal/gitenv.sh, but not sourced\ngit -C \"$1\" status\n",
	})
	if !strings.Contains(strings.Join(got, "\n"), "without sourcing scripts/internal/gitenv.sh") {
		t.Errorf("a script that only names gitenv.sh in a comment passed the scan; findings: %q", got)
	}
}

func scanTree(t *testing.T, files map[string]string) []string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := scanRepo(root)
	if err != nil {
		t.Fatal(err)
	}
	return got
}
