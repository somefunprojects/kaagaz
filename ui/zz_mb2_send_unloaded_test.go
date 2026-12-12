package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// R25a: "Send refuses any base draft that is Orphaned, Unchecked, or whose
// base is not the current scope." A base draft kept from an earlier window
// is Unchecked until the review attaches its base file. While the review is
// still loading (nothing shown yet), seal's curScope is "" and the Unchecked
// guard is skipped: the draft goes to the agent, against a base nobody
// checked it on (the merge base may have moved since it was written).
func TestZZMB2UncheckedBaseDraftSentWhileReviewLoading(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	oldA := "package p\n\nfunc A() int {\n\treturn 1\n}\n"
	uiMBWrite(t, repo, "a.go", oldA)
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "m1")
	m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBWrite(t, repo, "a.go", "package p\n\nfunc A() int {\n\treturn 2\n}\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat")
	state := filepath.Join(dir, "state")

	// Window 1: a comment on the removed line, left as a draft.
	l1, err := OpenLoop(LoopOptions{Root: repo, MergeBase: true, StateDir: state, Open: "a.go", Font: testFont(), Port: &g84Port{root: repo}, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	s1 := newSurface(t, l1.W)
	s1.settle()
	if l1.W.rv.shown == nil {
		t.Fatalf("window 1: no review (%q)", l1.W.rv.err)
	}
	start := strings.Index(oldA, "\treturn 1\n")
	v, err := l1.Book.AddBase("a.go", comments.BaseSelection{
		Base: l1.W.rv.shown.Scope, Label: l1.W.rv.shown.BaseLabel(),
		Text: oldA, Start: start, End: start + len("\treturn 1\n"), Quote: "\treturn 1\n",
	}, "why was return 1 removed", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	l1.W.BookChanged()
	s1.settle()
	if err := l1.Close(); err != nil {
		t.Fatal(err)
	}

	// Window 2: the review's first load is held after DefaultBase.
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	old := testHookAfterDefaultBase
	testHookAfterDefaultBase = func() { <-release }
	t.Cleanup(func() { free(); testHookAfterDefaultBase = old })

	p := &g84Port{root: repo}
	l2, err := OpenLoop(LoopOptions{Root: repo, MergeBase: true, StateDir: state, Open: "a.go", Font: testFont(), Port: p, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	defer free()
	s2 := newSurface(t, l2.W)
	for range 5 {
		s2.frame()
	}
	if l2.W.rv.shown != nil {
		t.Fatal("setup: review already shown; the hold did not take")
	}
	isDraft := func() bool {
		return slices.ContainsFunc(l2.Book.Draft(), func(d comments.DraftItem) bool { return d.ID == v.ID })
	}
	if !isDraft() {
		t.Fatal("setup: base draft not kept across windows")
	}
	if got, ok := l2.W.baseView(v.ID); !ok || got.Status != comments.Unchecked {
		t.Fatalf("setup: base draft = %+v (ok=%v), want Unchecked", got.Status, ok)
	}
	l2.W.Run(s2.h, CmdSend)
	s2.until("send finished", func() bool { return !l2.W.sendPending && !l2.W.sealing })
	for range 5 {
		s2.frame()
	}
	if !isDraft() || len(p.prompts()) != 0 {
		t.Fatalf("an Unchecked base draft was sealed while no review was shown (draft kept=%v, prompts=%d); want refused and kept", isDraft(), len(p.prompts()))
	}
}
