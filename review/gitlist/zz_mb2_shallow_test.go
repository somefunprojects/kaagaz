package gitlist

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// A shallow clone of a feature branch: the branch and main share history,
// but the clone holds neither's ancestors, so `git merge-base` exits 1.
// DefaultBase takes exit 1 as "no common history" and the header says so:
// a false statement, and the base falls to HEAD, hiding the branch's
// commits. A shallow repository must not be called "no common history".
func TestZZMB2ShallowCloneIsNotNoCommonHistory(t *testing.T) {
	up, m1 := mbInitRepo(t, "main")
	mbGit(t, up, "switch", "-q", "-c", "feat")
	mbWrite(t, up, "a.go", "package a\n\nfunc F() int { return 2 }\n")
	mbGit(t, up, "commit", "-q", "-am", "feat-1")
	mbWrite(t, up, "a.go", "package a\n\nfunc F() int { return 3 }\n")
	mbGit(t, up, "commit", "-q", "-am", "feat-2")
	mbGit(t, up, "switch", "-q", "main")
	mbWrite(t, up, "b.go", "package a\n\nvar B = 1\n")
	mbGit(t, up, "add", ".")
	mbGit(t, up, "commit", "-q", "-m", "main-2")

	clone := filepath.Join(t.TempDir(), "clone")
	mbGit(t, filepath.Dir(clone), "clone", "-q", "--depth=1", "--no-single-branch", "file://"+up, clone)
	mbGit(t, clone, "switch", "-q", "feat")
	if s := mbGit(t, clone, "rev-parse", "--is-shallow-repository"); s != "true" {
		t.Fatalf("setup: clone not shallow: %q", s)
	}

	res, err := DefaultBase(context.Background(), clone, Options{})
	if err != nil {
		t.Fatalf("DefaultBase: %v", err)
	}
	if res.Kind == BaseNoCommonHistory || strings.Contains(res.Spec(), "no common history") {
		t.Fatalf("shallow clone (true merge base %s not fetched) reported as %q (Kind=%d, ID=%s): it has common history", m1[:12], res.Spec(), res.Kind, res.ID[:12])
	}
}
