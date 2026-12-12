package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
)

// TestZZMBBaseCommentOrphanedOnHiddenMoveRefusedAtSend tests that when the
// review base moves (via reload while the review pane is hidden on a file tab)
// and a removed line that has a base draft is no longer in the new base, CmdSend
// re-evaluates the base draft against the moved base and refuses to send it as
// orphaned (R84 / R25a).
func TestZZMBBaseCommentOrphanedOnHiddenMoveRefusedAtSend(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	oldA1 := "package p\n\nfunc A() int {\n\treturn 1\n}\n"
	oldB := "package p\n\nfunc B() int {\n\treturn 10\n}\n"
	uiMBWrite(t, repo, "a.go", oldA1)
	uiMBWrite(t, repo, "b.go", oldB)
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "m1")
	m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	uiMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	// m2 changes a.go's base line (return 1 -> return 2) so oldA1's removed line
	// does not exist in m2.
	uiMBWrite(t, repo, "a.go", "package p\n\nfunc A() int {\n\treturn 2\n}\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "m2")
	m2 := uiMBGit(t, repo, "rev-parse", "HEAD")

	// Branch feat from m2, reset local main & origin/main back to m1 initially.
	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBGit(t, repo, "branch", "-f", "main", m1)
	uiMBWrite(t, repo, "a.go", "package p\n\nfunc A() int {\n\treturn 99\n}\n")
	uiMBWrite(t, repo, "b.go", "package p\n\nfunc B() int {\n\treturn 20\n}\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat")

	p := &g84Port{root: repo}
	l, err := OpenLoop(LoopOptions{
		Root:      repo,
		MergeBase: true,
		StateDir:  filepath.Join(dir, "state"),
		Open:      "a.go",
		Font:      testFont(),
		Port:      p,
		Strict:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()

	if l.W.rv.shown == nil {
		t.Fatal("initial review did not load")
	}
	scope1 := l.W.rv.shown.Scope

	// Add a base draft on "\treturn 1\n" from m1.
	startA := strings.Index(oldA1, "\treturn 1\n")
	endA := startA + len("\treturn 1\n")
	v, err := l.Book.AddBase("a.go", comments.BaseSelection{
		Base:  scope1,
		Label: l.W.rv.shown.BaseLabel(),
		Text:  oldA1,
		Start: startA,
		End:   endA,
		Quote: "\treturn 1\n",
	}, "check removed return 1", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	l.W.BookChanged()
	s.frame()
	if got, ok := l.W.baseView(v.ID); !ok || got.Status != comments.Current {
		t.Fatalf("initial base draft status = %v (ok=%v), want Current", got.Status, ok)
	}

	// Start reload against m2 while review is shown, then hide the review tab
	// while the load is in flight so doc2 lands while review is hidden.
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m2)
	started := make(chan struct{})
	gate := make(chan struct{})
	var once sync.Once
	oldHook := testHookTreeRead
	testHookTreeRead = func() {
		once.Do(func() { close(started) })
		<-gate
	}
	t.Cleanup(func() { testHookTreeRead = oldHook })

	loads := l.W.ReviewLoads()
	l.W.Run(s.h, CmdReviewReload)
	s.frame()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(gate)
		t.Fatal("reload did not start")
	}

	l.W.Open(s.h, "b.go", nil)
	if rvTab := l.W.reviewTab(); rvTab != nil {
		l.W.closeReviewNow(s.h, l.W.whereIs(rvTab), rvTab)
	}
	s.frame()
	close(gate)

	s.until("reloaded against m2", func() bool {
		return l.W.ReviewLoads() > loads && !l.W.Busy() && l.W.rv.shown != nil && l.W.rv.shown.Scope != scope1
	})
	s.settle()

	// Send while review tab stays closed: the orphaned base draft must NOT be sent.
	l.W.Run(s.h, CmdSend)
	s.settle()

	if got := len(p.prompts()); got != 0 {
		t.Fatalf("sent %d batches containing an orphaned base comment after base move to m2; want 0 sent (refused)", got)
	}
	after, ok := l.W.baseView(v.ID)
	if !ok {
		t.Fatal("base draft disappeared")
	}
	if after.Status != comments.Orphaned {
		t.Fatalf("base draft status after move to m2 = %v, want Orphaned", after.Status)
	}
}

// TestZZMBBaseCommentDetachedWhenFileLeavesDiffOnBaseMove tests that when the
// base moves to a commit that already includes a file's changes (so the file is
// no longer in the review doc), any base comment on that file is detached from
// the old base rather than staying Current against the superseded scope.
func TestZZMBBaseCommentDetachedWhenFileLeavesDiffOnBaseMove(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	oldA1 := "package p\n\nfunc A() int {\n\treturn 1\n}\n"
	oldB := "package p\n\nfunc B() int {\n\treturn 10\n}\n"
	uiMBWrite(t, repo, "a.go", oldA1)
	uiMBWrite(t, repo, "b.go", oldB)
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "m1")
	m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	uiMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	// m2 merges the exact change to a.go (return 99), leaving b.go unchanged at return 10.
	uiMBWrite(t, repo, "a.go", "package p\n\nfunc A() int {\n\treturn 99\n}\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "m2")
	m2 := uiMBGit(t, repo, "rev-parse", "HEAD")

	// Branch feat from m2, reset main/origin/main to m1 initially, change b.go.
	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBGit(t, repo, "branch", "-f", "main", m1)
	uiMBWrite(t, repo, "b.go", "package p\n\nfunc B() int {\n\treturn 20\n}\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat")

	l, err := OpenLoop(LoopOptions{
		Root:        repo,
		MergeBase:   true,
		StateDir:    filepath.Join(dir, "state"),
		Open:        "a.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()

	scope1 := l.W.rv.shown.Scope
	startA := strings.Index(oldA1, "\treturn 1\n")
	endA := startA + len("\treturn 1\n")
	v, err := l.Book.AddBase("a.go", comments.BaseSelection{
		Base:  scope1,
		Label: l.W.rv.shown.BaseLabel(),
		Text:  oldA1,
		Start: startA,
		End:   endA,
		Quote: "\treturn 1\n",
	}, "check removed return 1", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	l.W.BookChanged()
	s.frame()

	// Move origin/main to m2: a.go has no diff against m2 anymore.
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m2)
	loads := l.W.ReviewLoads()
	l.W.Run(s.h, CmdReviewReload)
	s.until("reloaded against m2", func() bool {
		return l.W.ReviewLoads() > loads && !l.W.Busy() && l.W.rv.shown != nil && l.W.rv.shown.Scope != scope1
	})
	s.settle()

	got, ok := l.W.baseView(v.ID)
	if !ok {
		t.Fatal("base draft disappeared")
	}
	if got.Status == comments.Current && got.NowBase == scope1 {
		t.Fatalf("a.go left the review on base move, but its base draft stayed Current on superseded scope %q", scope1)
	}
}
