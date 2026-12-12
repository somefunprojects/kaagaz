package ui

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// rev3MarksFailOnce reports one write-behind failure, as a full disk would.
type rev3MarksFailOnce struct {
	reviewdoc.Behind
	said atomic.Bool
}

func (m *rev3MarksFailOnce) Failure() error {
	if m.said.CompareAndSwap(false, true) {
		return errors.New("disk full")
	}
	return nil
}

// MINOR [rare]: the periodic check (F2(ii)) says "<path> changed since the
// review loaded" with no user action, replacing whatever note is up unless it
// is the send's. A note said only once, here "Review marks not saved: ... (kept
// for this session)", is gone within ~2 s if an agent writes a file (here one the review has no row for):
// the user never learns their marks are not on disk. Before F2(ii) such a change was said at a
// focus change or key (the user's own act) or a host report (F2(i)).
func TestZZRev3F2iiPeriodicLookReplacesMarksNotSavedNote(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	b, ok := w.cfg.Marks.(reviewdoc.Behind)
	if !ok {
		t.Skip("premise: marks store does not write behind")
	}
	// the whole look's turn comes within a second: the note goes up now
	for d := time.Now().Add(15 * time.Second); time.Now().Before(d); time.Sleep(10 * time.Millisecond) {
		r.s.frame()
		if u := time.Until(w.rv.fullNext); !w.rv.fullNext.IsZero() && u > 0 && u < time.Second {
			break
		}
	}
	w.cfg.Marks = &rev3MarksFailOnce{Behind: b}
	r.s.frame()
	if got := w.Message(); !strings.Contains(got, "Review marks not saved") {
		t.Fatalf("premise: marks note not said: %q", got)
	}
	posted, load0 := time.Now(), w.rv.load
	uiMBWrite(t, r.root, "brandnew.txt", "new\n") // an agent writes a file the review holds no row for
	for w.rv.moved == "" && time.Since(posted) < 4*time.Second {
		r.s.frame()
		time.Sleep(20 * time.Millisecond)
	}
	if w.rv.moved == "" {
		t.Fatalf("premise: the periodic look did not mark the head within 4 s (reloaded=%v cov=%q)", w.rv.load != load0, r.cov())
	}
	r.s.frame()
	if time.Since(posted) >= msgFor {
		t.Skip("premise: the note's 6 s ran out first")
	}
	if got := w.Message(); !strings.Contains(got, "Review marks not saved") {
		t.Fatalf("the marks failure note was replaced %v after it was said, while up: %q", time.Since(posted).Round(time.Millisecond), got)
	}
}
