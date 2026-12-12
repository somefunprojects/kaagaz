package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// R25a: when the base moves between loads, marks whose Content, Old and New
// digests all still match are carried into the new scope. The commonest
// move is a fetch while the editor is closed: close, `git fetch` moves
// origin/main, open again. The new window's session has no previous scope,
// so nothing is carried and every tick is gone, though a.go (base and new
// side unchanged) is byte for byte what was reviewed. Nor is the move said.
func TestZZMB2TicksNotCarriedAcrossReopenAfterFetch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	uiMBWrite(t, repo, "a.go", "package p\n\nfunc A() int { return 1 }\n")
	uiMBWrite(t, repo, "b.go", "package p\n\nfunc B() int { return 1 }\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "m1")
	m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	uiMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	uiMBWrite(t, repo, "c.go", "package p\n\nvar C = 1\n") // main-2 touches only c.go
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "m2")
	m2 := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBGit(t, repo, "branch", "-f", "main", m1)
	uiMBWrite(t, repo, "a.go", "package p\n\nfunc A() int { return 2 }\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat")
	state := filepath.Join(dir, "state")
	open := func() (*Loop, *surface) {
		l, err := OpenLoop(LoopOptions{Root: repo, MergeBase: true, StateDir: state, Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		s := newSurface(t, l.W)
		s.settle()
		if l.W.rv.shown == nil {
			t.Fatalf("no review: %q", l.W.rv.err)
		}
		return l, s
	}
	stateOf := func(l *Loop, path string) reviewdoc.State {
		t.Helper()
		for _, it := range l.W.rv.shown.Items {
			if it.NewPath == path {
				return it.State
			}
		}
		t.Fatalf("no item %s", path)
		return 0
	}

	l1, _ := open()
	for _, it := range l1.W.rv.shown.Items {
		if it.NewPath == "a.go" {
			if err := l1.W.rv.sess.Mark(it.Content); err != nil {
				t.Fatal(err)
			}
		}
	}
	l1.W.refreshReview()
	if stateOf(l1, "a.go") != reviewdoc.Reviewed {
		t.Fatal("setup: a.go not marked")
	}
	scope1 := l1.W.rv.shown.Scope
	if err := l1.Close(); err != nil {
		t.Fatal(err)
	}

	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m2) // the fetch, while closed

	l2, _ := open()
	defer l2.Close()
	if l2.W.rv.shown.Scope == scope1 {
		t.Fatal("setup: base did not move")
	}
	if got := stateOf(l2, "a.go"); got != reviewdoc.Reviewed {
		t.Fatalf("a.go (base and new side unchanged by the fetch) = %v after reopen, want Reviewed (carried as within one window)", got)
	}
}
