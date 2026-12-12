package testrig

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// h6: loop-demo's 12-after-restart lost its caret under load. The restart
// paints its first frame, then waits for idle (the review's load); the
// file editor's first frame started its blink on the rig's clock (a minute
// ahead of the wall's), so the caret's phase in the frame after idle hung
// on how long the load took: off from 530 ms to 1060 ms, on to 1590, ...
// Holding the review's marks read 800 ms at the restart made it fail every
// time (view/editor.go's first-frame blink start; view TestH6* times it by
// hand). The hold is the load's lateness itself: with the fix no phase of
// it may matter.
type h6SlowMarks struct {
	reviewdoc.Store
	delay time.Duration
	once  *atomic.Bool
}

func (s h6SlowMarks) Marks(scope string) ([]reviewdoc.Mark, error) {
	if s.delay > 0 && s.once.CompareAndSwap(false, true) {
		time.Sleep(s.delay)
	}
	return s.Store.Marks(scope)
}

func TestH6RestartCaretWithTheReviewLoadLate(t *testing.T) {
	if testing.Short() {
		t.Skip("plays loop-demo twice with a held load")
	}
	for _, d := range []time.Duration{800 * time.Millisecond, 1800 * time.Millisecond} {
		t.Run(d.String(), func(t *testing.T) {
			t.Parallel()
			opens := 0
			Run(t, "../testdata/scenarios/loop-demo.txt", Options{Marks: func(path string) reviewdoc.Store {
				opens++
				var hold time.Duration
				if opens == 2 { // the restart's open
					hold = d
				}
				return h6SlowMarks{reviewdoc.NewFileStore(path), hold, new(atomic.Bool)}
			}})
		})
	}
}
