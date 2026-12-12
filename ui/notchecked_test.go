package ui

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
)

// A look at the tree that ends without an answer (an error, its 60 s
// bound) says a final word: the head claim.NotChecked, the claim's lines
// (kgz review text) headed by claim.NotCheckedReload. "checking for
// changes…" is said only while a look is under way, or after one
// cancelled, as before (front, 2026-12-11).

// lookWith makes the next looks answer as look does.
func lookWith(t *testing.T, look func(context.Context, *changeset.ChangeSet) (string, error)) {
	t.Helper()
	prev := reviewMoved
	reviewMoved = look
	t.Cleanup(func() { reviewMoved = prev })
}

func failedLook(context.Context, *changeset.ChangeSet) (string, error) {
	return "", errors.New("git: list failed")
}

func cleanLook(ctx context.Context, cs *changeset.ChangeSet) (string, error) { return cs.Moved(ctx) }

func (r *unaccRig) notCheckedLine() string {
	return claim.NotCheckedReload(r.l.W.keyName(CmdReviewReload))
}

// the claim's lines say it: the text's first line, and the long claim's
func (r *unaccRig) saysNotChecked(t *testing.T, want bool, when string) {
	t.Helper()
	w := r.l.W
	first := rev1f2iFirstLine(w.ReviewText())
	if (first == r.notCheckedLine()) != want {
		t.Fatalf("%s: review text's first line %q, want the not-checked line %v", when, first, want)
	}
	w.rv.long = true
	long := w.codeOptions().Claim
	w.rv.long = false
	if slices.Contains(long, r.notCheckedLine()) != want {
		t.Fatalf("%s: the long claim %q, want the not-checked line %v", when, long, want)
	}
}

func TestNotCheckedAfterFailedLook(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{{"error", errors.New("git: list failed")}, {"time_bound", context.DeadlineExceeded}} {
		t.Run(tc.name, func(t *testing.T) {
			r := unaccOpen(t, map[string]string{})
			r.saysNotChecked(t, false, "premise")
			lookWith(t, func(context.Context, *changeset.ChangeSet) (string, error) { return "", tc.err })
			r.l.W.lookAtTree()
			r.s.settle()
			if got, want := r.cov(), "1 reviewed · 0 open · "+claim.NotChecked; got != want {
				t.Fatalf("after a failed look: header %q, want %q", got, want)
			}
			if _, col := r.l.W.Coverage(); col != r.l.W.th.NeedsYou {
				t.Fatalf("after a failed look: header colour %v, want NeedsYou (as not reloaded)", col)
			}
			r.saysNotChecked(t, true, "after a failed look")
		})
	}
}

func TestNotCheckedClearedByLaterLook(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	lookWith(t, failedLook)
	r.l.W.lookAtTree()
	r.s.settle()
	if !strings.HasSuffix(r.cov(), claim.NotChecked) {
		t.Fatalf("premise: header %q", r.cov())
	}
	reviewMoved = cleanLook
	r.l.W.lookAtTree()
	r.s.settle()
	if got := r.cov(); got != "1 reviewed · 0 open" {
		t.Fatalf("after a later clean look: header %q", got)
	}
	r.saysNotChecked(t, false, "after a later clean look")

	// one that finds a change says that
	reviewMoved = failedLook
	r.l.W.lookAtTree()
	r.s.settle()
	reviewMoved = cleanLook
	// a new file, not the open n.txt: the store's poll of an open file
	// reloads the review, which would race the look
	uiMBWrite(t, r.root, "brandnew.txt", "by the agent\n")
	r.l.W.lookAtTree()
	r.s.settle()
	if got := r.cov(); !strings.Contains(got, claim.ChangedShort) || strings.Contains(got, claim.NotChecked) {
		t.Fatalf("after a later look finding a change: header %q", got)
	}
	if first := rev1f2iFirstLine(r.l.W.ReviewText()); !strings.HasPrefix(first, "WITHDRAWN") {
		t.Fatalf("after a later look finding a change: text's first line %q", first)
	}
}

func TestNotCheckedClearedByReload(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	lookWith(t, failedLook)
	r.l.W.lookAtTree()
	r.s.settle()
	if !strings.HasSuffix(r.cov(), claim.NotChecked) {
		t.Fatalf("premise: header %q", r.cov())
	}
	reviewMoved = cleanLook
	r.l.W.Run(r.s.h, CmdReviewReload)
	r.s.settle()
	if got := r.cov(); got != "1 reviewed · 0 open" {
		t.Fatalf("after a reload: header %q", got)
	}
	r.saysNotChecked(t, false, "after a reload")
}

// A look under way says "checking…", after a failed one too; one
// cancelled keeps today's word, or leaves "not checked" where it was.
func TestNotCheckedLookInFlightAndCancelSayChecking(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	lookWith(t, failedLook)
	w.lookAtTree()
	r.s.settle()
	started, release := make(chan struct{}), make(chan struct{})
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		close(started)
		<-release
		return cs.Moved(ctx)
	}
	w.lookAtTree()
	<-started
	if got, want := r.cov(), "1 reviewed · 0 open · "+claim.Unconfirmed; got != want {
		close(release)
		t.Fatalf("a look in flight after a failed one: header %q, want %q", got, want)
	}
	close(release)
	r.s.settle()
	if got := r.cov(); got != "1 reviewed · 0 open" {
		t.Fatalf("after it: header %q", got)
	}

	reviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) { return "", context.Canceled }
	w.lookAtTree()
	r.s.settle()
	if got, want := r.cov(), "1 reviewed · 0 open · "+claim.Unconfirmed; got != want {
		t.Fatalf("after a cancelled look: header %q, want %q", got, want)
	}
	r.saysNotChecked(t, false, "after a cancelled look")
	// a failed look then a cancelled one: the cancel leaves the word
	// (Neon round 1)
	reviewMoved = failedLook
	w.lookAtTree()
	r.s.settle()
	reviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) { return "", context.Canceled }
	w.lookAtTree()
	r.s.settle()
	if got, want := r.cov(), "1 reviewed · 0 open · "+claim.NotChecked; got != want {
		t.Fatalf("a failed look then a cancelled one: header %q, want %q", got, want)
	}
	r.saysNotChecked(t, true, "a failed look then a cancelled one")
}

// A host's look (F2(i)) that fails with the pane hidden says it when the
// pane shows; the shown pane's 2 s check (F2(ii), the rows' stats till its
// whole look) does not clear it.
func TestNotCheckedHostLookWhileHidden(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.frame()
	if w.reviewShown() {
		t.Fatal("premise: review pane hidden")
	}
	lookWith(t, failedLook)
	uiMBWrite(t, r.root, "brandnew.txt", "by the agent\n")
	w.CheckDisk(filepath.Join(r.root, "brandnew.txt"))
	r.rest(300 * time.Millisecond)
	if w.rv.looking || !strings.HasSuffix(r.cov(), claim.NotChecked) {
		t.Fatalf("a failed host look, pane hidden: looking=%v header %q", w.rv.looking, r.cov())
	}
	w.cfg.Layout = LayoutSplit
	w.Run(r.s.h, CmdReviewPane)
	r.rest(2500 * time.Millisecond) // a 2 s check's stat look runs; its whole look is 10 s after the failed one
	if got := r.cov(); !strings.HasSuffix(got, claim.NotChecked) {
		t.Fatalf("shown, after a 2 s check: header %q", got)
	}
	r.saysNotChecked(t, true, "shown")
}

// Narrow, the word is never folded into "+N" (as "not reloaded").
func TestNotCheckedKeptInNarrowForms(t *testing.T) {
	for _, counts := range []string{claim.Marks(1, 0, 0, 0), claim.Marks(3, 2, 1, 1), claim.Marks(0, 0, 0, 0)} {
		cov := counts + " · " + claim.NotChecked
		forms, warn := coverageForms(cov, counts)
		if !warn {
			t.Fatalf("%q: no warn", cov)
		}
		for _, f := range forms {
			if !slices.Contains(strings.Split(f, " · "), claim.NotChecked) {
				t.Fatalf("%q: the form %q folds the word", cov, f)
			}
		}
	}
}

// Done is false while the head says the shown state is stale: changed
// since loaded too, not only not checked (front, 2026-12-11).
func TestStaleHeadIsNotDone(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	if !w.progressNow().Done() {
		t.Fatalf("premise: not done before the look: %+v", w.progressNow())
	}
	uiMBWrite(t, r.root, "brandnew.txt", "by the agent\n")
	w.lookAtTree()
	r.s.settle()
	if cov := r.cov(); !strings.Contains(cov, claim.ChangedShort) {
		t.Fatalf("premise: header %q", cov)
	}
	if w.progressNow().Done() {
		t.Fatalf("Done beside %q", r.cov())
	}
	w.Run(r.s.h, CmdReviewReload)
	r.s.settle()
	if strings.Contains(r.cov(), claim.ChangedShort) {
		t.Fatalf("premise: header after reload %q", r.cov())
	}
	t.Logf("after the reload: header %q, done %v", r.cov(), w.progressNow().Done())
}
