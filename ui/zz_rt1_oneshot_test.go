package ui

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/wire"
)

// Reviewer tests (rt1) for the one-shot review text with no file open.
// The promise (owner's ruling): one ask loads, answers and holds nothing
// afterwards: no goroutine or work still running after the answer.

// rt1CountStore is a marks store that counts the reads made after armed.
type rt1CountStore struct {
	reviewdoc.Store
	armed atomic.Bool
	after atomic.Int32
}

func (s *rt1CountStore) Marks(scope string) ([]reviewdoc.Mark, error) {
	if s.armed.Load() {
		s.after.Add(1)
	}
	return s.Store.Marks(scope)
}

// TestZZRT1OneShotLoaderWorksAfterListOnlyAnswer: the one-shot answers
// "list only" once git's list is in and the load has not finished within
// listGraceOnce. It cancels the load's context but does not wait for the
// load: the loader goroutine goes on after the answer (ledger.Build,
// gounits.SplitWith and reviewdoc.Open take no context) and reads (and may
// carry marks into) the marks store after the ask was answered. The hook
// here stands for a change set load that is slower than git's list; it
// returns at the answer or after 1 s, whichever comes first, so a one-shot
// that joins its loader before answering passes.
func TestZZRT1OneShotLoaderWorksAfterListOnlyAnswer(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	store := &rt1CountStore{Store: reviewdoc.NewMemStore()}
	answered := make(chan struct{})
	var once sync.Once
	answer := func() { once.Do(func() { close(answered) }) }
	was := testHookTreeRead
	testHookTreeRead = func() {
		select {
		case <-answered:
		case <-time.After(time.Second):
		}
	}
	t.Cleanup(func() {
		answer()
		testHookTreeRead = was
	})
	_, ctl := newEmptyGitWorkspace(t, root, func(c *Config) { c.Marks = store })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	store.armed.Store(true)
	answer()
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	if !strings.HasPrefix(v.Text, listOnly) {
		// a one-shot that waits for its load answers with the review: then
		// nothing may run after it either (checked below)
		t.Logf("answer was not list only (fine): %.60q", v.Text)
	}
	time.Sleep(1500 * time.Millisecond)
	if n := store.after.Load(); n != 0 {
		t.Fatalf("the one-shot's loader read the marks store %d time(s) after the ask was answered (%.40q): its goroutine outlived the answer (promise: nothing still running after the answer)", n, v.Text)
	}
}

// TestZZRT1OneShotListOnlyNeverBecomesTheReview: the "list only" answer says
// "diffs still building", but the one-shot cancels its build when it
// answers, so nothing builds. While a load takes longer than git's list plus
// listGraceOnce (here 700 ms, as an 800-file tree under writes does), every
// later ask starts from nothing and answers "list only" again: with no file
// open an agent never gets the diffs, however long it waits, and the text
// it got claimed work in progress that was stopped.
func TestZZRT1OneShotListOnlyNeverBecomesTheReview(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	was := testHookTreeRead
	testHookTreeRead = func() { time.Sleep(700 * time.Millisecond) }
	t.Cleanup(func() { testHookTreeRead = was })
	_, ctl := newEmptyGitWorkspace(t, root, nil)

	var last wire.ViewInfo
	var listOnlyAnswers int
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		cancel()
		if err != nil {
			t.Fatalf("ask %d: %v", i+1, err)
		}
		if strings.HasPrefix(v.Text, listOnly) {
			listOnlyAnswers++
		}
		last = v
		time.Sleep(1500 * time.Millisecond) // over twice the build's time: "still building" is over
	}
	if strings.HasPrefix(last.Text, listOnly) || !strings.Contains(last.Text, "func A()") {
		t.Fatalf("after %d answers saying %q and 1.5 s waits each, the third ask is still not the review (list-only answers: %d):\n%s", listOnlyAnswers, listOnly, listOnlyAnswers, last.Text)
	}
}

// TestZZRT1OneShotPagesOfOneVersion (small): every page ask is a new
// one-shot build. When page 1's build finished inside the grace and page
// 2's did not (a slower load: here the second load takes 700 ms), page 2 is
// answered from a "list only" build of another version and the read fails
// as "changed" although nothing in the repository changed: kgz review text
// --all with no file open fails on an unchanged repository.
func TestZZRT1OneShotPagesOfOneVersion(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	for i := 0; i < 150; i++ {
		name := "pkg/file_" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + "_long_item_name.go"
		writeFile(t, root, name, "package p\n\nfunc Func_"+string(rune('A'+i%26))+"() int { return 12345 }\n")
	}
	var loads atomic.Int32
	was := testHookTreeRead
	testHookTreeRead = func() {
		if loads.Add(1) >= 2 {
			time.Sleep(700 * time.Millisecond)
		}
	}
	t.Cleanup(func() { testHookTreeRead = was })
	_, ctl := newEmptyGitWorkspace(t, root, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p1, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if strings.HasPrefix(p1.Text, listOnly) || p1.Pages < 2 {
		t.Skipf("premise: page 1 should be the full review in 2+ pages, got pages=%d %.40q", p1.Pages, p1.Text)
	}
	p2, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 2, Version: p1.Version})
	if err != nil {
		t.Fatalf("page 2 of version %s on an unchanged repository: %v", p1.Version, err)
	}
	if p2.Version != p1.Version {
		t.Fatalf("page 2 version %s, page 1 version %s, repository unchanged", p2.Version, p1.Version)
	}
}
