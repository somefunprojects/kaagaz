// Promise broken (review 1 of ui): Busy() "reports whether background work is under way: a
// save ... a review being loaded". After cmd-S finishes, Busy() can be false while the review
// pane still shows the pre-save document ("No changes ...") until the store's poll fires;
// settle() and every script Until built on Busy() are then flaky (seen 1 in 40 runs).
// Repro: type, cmd-S, frame until !Busy(): ReviewText says "No changes against the session base".
package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

func TestZZReview1NotBusyMeansReviewHasTheSave(t *testing.T) {
	if testing.Short() {
		t.Skip("200-iteration race soak; runs in scripts/check full")
	}
	for i := 0; i < 200; i++ {
		l, _ := newLoop(t)
		s := newSurface(t, l.W)
		d := s.driver()
		s.settle()
		d.GoTo("func Dist")
		d.Type("// one\n")
		d.Chord('S', 0)
		s.settle()
		total := l.W.Summary().Total
		l.Close()
		if total == 0 {
			t.Fatalf("run %d: after a save the workspace says it is idle, yet the review shows no change", i)
		}
	}
}

// Promise checked: a mark made while the review is reloading (the user saving
// in the other pane) is kept, shown, and comes back after a restart.
func TestZZReview1MarkDuringReloadIsKept(t *testing.T) {
	l, o := newLoop(t)
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	d.GoTo("func Dist")
	d.Type("// one\n")
	d.GoTo("func (r Rect) Center")
	d.Type("// two\n")
	d.GoTo("func (r Rect) Empty")
	d.Type("// three\n")
	d.Chord('S', 0)
	s.until("three review items", func() bool { return l.W.Summary().Total >= 3 && !l.W.Busy() })
	total := l.W.Summary().Total
	inflight := 0
	for i := 0; i < total; i++ {
		d.Chord('\\', port.ModAlt)
		d.GoTo("package geometry")
		d.Type(" ")
		d.Key(port.KeyBackspace, 0)
		d.Chord('S', 0)
		s.frame()
		d.Chord('R', port.ModAlt)
		// Changed (plain text retired): n, m became show the next unreviewed item, cmd-E
		if n := itemIndex(l.W, Sample, "unreviewed"); n >= 0 {
			if err := l.W.ShowReviewItem(s.h, n); err != nil {
				t.Fatal(err)
			}
		}
		s.frame()
		if l.W.rv.loading {
			inflight++
		}
		d.Press("ctrl-alt-E")
		s.frame()
		if strings.HasPrefix(l.W.Message(), "not marked") {
			t.Fatalf("mark refused during a reload: %q", l.W.Message())
		}
	}
	t.Logf("%d of %d marks made with a reload in flight", inflight, total)
	s.settle()
	time.Sleep(300 * time.Millisecond)
	s.settle()
	if got := l.W.Summary(); got.Reviewed != total {
		t.Fatalf("marked %d items one by one during reloads; the review says %d of %d", total, got.Reviewed, got.Total)
	}
	l.Close()
	l2, _ := zzReopen(t, o)
	if r := l2.W.Summary().Reviewed; r != total {
		t.Fatalf("after restart %d of %d reviewed, want all", r, total)
	}
}
