package testgit

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Review gitenv3: the shell word scan only looks at sh/bash/zsh/dash/ksh
// scripts. scripts/scorecard is `#!/usr/bin/env python3`, runs git through
// subprocess with the inherited environment, and is run by a test script
// (scripts/land_faillog_test.sh). Today that caller sources gitenv.sh first, so
// the env is clean, but the scan would not notice a Python (or perl, ruby, ...)
// test script, or a new caller that does not clear GIT_*.
//
// The promise: every executable script with a #! line outside refs/ and notes/
// that mentions the word git is a shell script the word scan covers (and so
// sources scripts/internal/gitenv.sh), or clears GIT_* itself.
func TestZZGitenvRev3NonShellInterpretersScanned(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	gitWord := regexp.MustCompile(`\bgit\b`)
	var bad []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			n := d.Name()
			if p != root && (n == "refs" || n == "notes" || strings.HasPrefix(n, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || len(b) < 2 || b[0] != '#' || b[1] != '!' {
			return nil
		}
		isSh, err := isShellScript(p, d.Name())
		if err != nil || isSh {
			return nil
		}
		text := string(b)
		if gitWord.MatchString(text) && !strings.Contains(text, "GIT_DIR") {
			rel, _ := filepath.Rel(root, p)
			first, _, _ := strings.Cut(text, "\n")
			bad = append(bad, filepath.ToSlash(rel)+" ("+first+")")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Fatalf("non-shell scripts mention git, are outside the word scan, and do not clear GIT_*:\n%s", strings.Join(bad, "\n"))
	}
}
