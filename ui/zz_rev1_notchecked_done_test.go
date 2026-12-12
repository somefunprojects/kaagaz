package ui

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
)

// BIG: when every item is reviewed and a look at the tree fails, the head
// reads "1 reviewed · 0 open · not checked" (NeedsYou colour), yet
// w.progressNow().Done() still returns true (ui/review.go:1294-1303,
// review/reviewdoc/build.go:582-584).
func TestZZRev1NotCheckedProgressDoneIsFalse(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"error", errors.New("git: list failed")},
		{"time_bound", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := unaccOpen(t, map[string]string{})
			w := r.l.W
			if !w.progressNow().Done() {
				t.Fatalf("premise: progressNow().Done() = false before failed look: %+v", w.progressNow())
			}

			lookWith(t, func(context.Context, *changeset.ChangeSet) (string, error) { return "", tc.err })
			w.lookAtTree()
			r.s.settle()

			cov, col := w.Coverage()
			wantCov := "1 reviewed · 0 open · " + claim.NotChecked
			if cov != wantCov || col != w.th.NeedsYou {
				t.Fatalf("premise: Coverage() = (%q, %v), want (%q, NeedsYou)", cov, col, wantCov)
			}
			if w.progressNow().Done() {
				t.Fatalf("FALSE DONE: progressNow().Done() is true while Coverage() says %q (%+v)", cov, w.progressNow())
			}
		})
	}
}
