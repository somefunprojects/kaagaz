package ui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

func rev2OpenRemote(t *testing.T, movedState *atomic.Int32) (*Workspace, *surface) {
	t.Helper()
	virtualRoot := "/remote/rev2-test"
	m := newMemStore(map[string]string{
		filepath.Join(virtualRoot, "main.go"): "package main\n\nfunc Main() {\n\tprintln(\"new\")\n}\n",
	})
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })

	cfg := Config{
		Root:   virtualRoot,
		Remote: true,
		Store:  m,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Strict: true,
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, facts := makeSyntheticRemoteCS(virtualRoot)
			return cs, facts, nil
		},
		ReviewMoved: func(context.Context, *changeset.ChangeSet) (string, error) {
			if movedState.Load() == 1 {
				return "", errors.New("remote: disconnected")
			}
			return "", nil
		},
	}
	w, err := New(cfg, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	s.until("remote review loaded", func() bool {
		return w.rv.shown != nil && !w.rv.loading && !w.rv.looking && !w.codeBuilding()
	})
	return w, s
}

// BIG: When a Results tab (e.g. search/lookup/OpenMultibuffer) is open on
// paneRight alongside Review, closing Review leaves focus on Results on
// paneRight (w.keysRole() == paneRight). Reopening Review via CmdReviewPane
// (toReview -> switchTo -> focusSide) skips w.lookAtTree() because
// ui/sides.go:29 gates it on w.keysRole() != paneRight. In a remote editor
// (where checkReview is disabled at ui/reviewtree.go:192), rv.unchecked stays
// stuck true ("not checked", NOT CHECKED in ReviewText) even after
// ReviewMoved recovers and the user closes and reopens the review.
func TestZZRev2NotCheckedCloseReopenWithResultsInPaneRightRemote(t *testing.T) {
	var movedState atomic.Int32
	w, s := rev2OpenRemote(t, &movedState)

	// Open a Results tab in paneRight alongside Review, then switch to Review
	// and fail a look -> rv.unchecked=true.
	if err := w.OpenMultibuffer(s.h, []string{"main.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.frame()
	movedState.Store(1)
	w.Run(s.h, CmdReviewPane)
	s.until("failed look landed", func() bool { return !w.rv.looking && w.rv.unchecked })
	if cov, _ := w.Coverage(); !strings.Contains(cov, claim.NotChecked) {
		t.Fatalf("premise: cov=%q", cov)
	}

	// Close Review -> focus stays on Results in paneRight (keysRole == paneRight).
	rv := w.reviewTab()
	w.closeReview(s.h, w.whereIs(rv), rv)
	s.frame()
	if w.reviewTab() != nil || w.keysRole() != paneRight {
		t.Fatalf("premise: reviewTab=%v keysRole=%v", w.reviewTab(), w.keysRole())
	}

	// Remote recovers; reopen Review via CmdReviewPane.
	movedState.Store(0)
	w.Run(s.h, CmdReviewPane)
	for i := 0; i < 10; i++ {
		s.frame()
		time.Sleep(15 * time.Millisecond)
	}
	s.until("looks settled", func() bool { return !w.rv.looking })

	if cov, _ := w.Coverage(); w.rv.unchecked || strings.Contains(cov, claim.NotChecked) {
		t.Fatalf("STUCK UNCHECKED after closing and reopening Review with Results in paneRight: cov=%q first=%q",
			cov, rev1f2iFirstLine(w.ReviewText()))
	}
}

// BIG: When Results and Review share paneRight and focus is already on
// paneRight, switching from Review to Results (CmdTabNext) and back to Review
// (CmdReviewPane) skips w.lookAtTree() at ui/sides.go:29 (w.keysRole() ==
// paneRight). In a remote editor (ui/reviewtree.go:192), rv.unchecked stays
// stuck true after ReviewMoved recovers.
func TestZZRev2NotCheckedSwitchResultsToReviewInPaneRightRemote(t *testing.T) {
	var movedState atomic.Int32
	w, s := rev2OpenRemote(t, &movedState)

	if err := w.OpenMultibuffer(s.h, []string{"main.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.frame()
	w.Run(s.h, CmdReviewPane)
	s.until("looks settled", func() bool { return !w.rv.looking })

	movedState.Store(1)
	w.lookAtTree()
	s.until("failed look landed", func() bool { return !w.rv.looking && w.rv.unchecked })

	w.Run(s.h, CmdTabNext)
	s.frame()
	if w.reviewShown() || w.keysRole() != paneRight {
		t.Fatalf("premise: reviewShown=%v keysRole=%v", w.reviewShown(), w.keysRole())
	}

	movedState.Store(0)
	w.Run(s.h, CmdReviewPane)
	for i := 0; i < 10; i++ {
		s.frame()
		time.Sleep(15 * time.Millisecond)
	}
	s.until("looks settled", func() bool { return !w.rv.looking })

	if cov, _ := w.Coverage(); w.rv.unchecked || strings.Contains(cov, claim.NotChecked) {
		t.Fatalf("STUCK UNCHECKED after switching Results -> Review in paneRight: cov=%q first=%q",
			cov, rev1f2iFirstLine(w.ReviewText()))
	}
}
