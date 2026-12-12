package testgit

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Review gitenv4: every script under scripts/ now sources
// "$(dirname "$0")/internal/gitenv.sh" unconditionally with `|| exit 2`. A rig
// that copies such a script into a throwaway tree and runs the copy must copy
// scripts/internal/gitenv.sh beside it, or the copy exits 2 before doing
// anything. The 12 scripts/*_test.sh rigs were updated; the four
// testrig/vm/review/zz_revguest{3,4,5,6}_attack.sh rigs copy scripts/vm alone
// and now stop with "rig broken: scripts/vm review did not reach the report"
// (scripts/vm line 21: .../scripts/internal/gitenv.sh: No such file or
// directory). The Go sandbox in testrig/zz_rigreview_check_test.go has the same
// hole for scripts/check (11 testrig tests fail; they are the proof there).
//
// The promise: a shell rig that copies a gitenv-sourcing script out of
// scripts/ also copies scripts/internal/gitenv.sh.
func TestZZGitenvRev4RigCopiesCarryGitenv(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cpScript := regexp.MustCompile(`(?m)^[^#\n]*\bcp\b[^\n]*/scripts/([A-Za-z0-9_.-]+)"`)
	sources := func(name string) bool {
		b, err := os.ReadFile(filepath.Join(root, "scripts", name))
		return err == nil && strings.Contains(string(b), "internal/gitenv.sh")
	}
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
		isSh, err := isShellScript(p, d.Name())
		if err != nil || !isSh {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text := string(b)
		var copied []string
		for _, m := range cpScript.FindAllStringSubmatch(text, -1) {
			if sources(m[1]) {
				copied = append(copied, "scripts/"+m[1])
			}
		}
		if len(copied) == 0 {
			return nil
		}
		if !regexp.MustCompile(`(?m)^[^#\n]*\bcp\b[^\n]*internal/gitenv\.sh`).MatchString(text) {
			rel, _ := filepath.Rel(root, p)
			bad = append(bad, filepath.ToSlash(rel)+" copies "+strings.Join(copied, ", ")+" without scripts/internal/gitenv.sh")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Fatalf("%d rig(s) run a copied script that will exit 2 at its gitenv.sh line:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}
