package testrig

// Review rev-fl2-marks (FASTLANE batch 2, piece fl-d, ruling R55(2)): a
// bulk mark (a lane, a file, a tag, a group) is one action of the person,
// on the UI thread.

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// revfl2Bulk is what one press of "mark lane" cost: how long it took, and
// how many times it read the marks (Store.Marks: one per rebuild of the
// review document) and wrote them (Put, PutAll, Delete: each rewrites the
// mark file).
type revfl2Bulk struct {
	took          time.Duration
	reads, writes int64
}

// revfl2CountingStore is the loop's mark file, counting its calls.
type revfl2CountingStore struct {
	*reviewdoc.FileStore
	reads, writes *atomic.Int64
}

func (s revfl2CountingStore) Marks(scope string) ([]reviewdoc.Mark, error) {
	s.reads.Add(1)
	return s.FileStore.Marks(scope)
}

func (s revfl2CountingStore) Put(m reviewdoc.Mark) error {
	s.writes.Add(1)
	return s.FileStore.Put(m)
}

func (s revfl2CountingStore) PutAll(ms []reviewdoc.Mark) error {
	s.writes.Add(1)
	return s.FileStore.PutAll(ms)
}

func (s revfl2CountingStore) Delete(scope string, c reviewdoc.ContentID) error {
	s.writes.Add(1)
	return s.FileStore.Delete(scope, c)
}

// revfl2BulkCost plays a review of n one-line changes (n files), opens it
// as code and presses "mark lane"; it returns what that one press cost.
func revfl2BulkCost(t *testing.T, n int) revfl2Bulk {
	t.Helper()
	var b strings.Builder
	// Changed (rev-textpane: every row of words wraps): the head's notes take
	// the 30-row window; 40 rows show the lane's first item as before
	b.WriteString("size 120 40\nloop f000.go\n\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "disk write f%03d.go \"package f\\n\\nvar X%d = 2\\n\"\n", i, i)
	}
	// The writes race the first load (R61, amended by rev-reviewload): a
	// load that missed some must say so, and ctrl-alt-L reads them all before
	// the items are counted.
	fmt.Fprintf(&b, "wait idle\nkey ctrl-alt-l\nwait idle\nwait items == %d\nframe\ncode-action 1 markLane:\nexpect summary Reviewed >= %d\n\n", n, n-5)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "-- f%03d.go --\npackage f\n\nvar X%d = 1\n", i, i)
	}
	sc, err := ParseText("revfl2-bulk.txt", b.String())
	if err != nil {
		t.Fatal(err)
	}
	var reads, writes atomic.Int64
	var t0 time.Time
	var r0, w0 int64
	var c revfl2Bulk
	idles := 0
	RunScenario(t, sc, Options{WaitFor: 120 * time.Second,
		Marks: func(path string) reviewdoc.Store {
			return revfl2CountingStore{reviewdoc.NewFileStore(path), &reads, &writes}
		},
		Step: func(l Line, probe func(string, ...string) (string, error)) {
			switch {
			case strings.HasPrefix(l.Raw, "wait idle"):
				idles++
				items, _ := probe("items")
				cov, _ := probe("coverage")
				switch {
				case idles == 1 && items != strconv.Itoa(n) && !strings.Contains(cov, claim.ChangedSinceLoaded):
					t.Errorf("the first load shows %s of %d items, the rest written while it ran, and says nothing: coverage %q", items, n, cov)
				case idles == 2 && strings.Contains(cov, claim.ChangedSinceLoaded):
					t.Errorf("after cmd-R and wait idle the notice stands: coverage %q", cov)
				}
			case l.Raw == "frame":
				t0, r0, w0 = time.Now(), reads.Load(), writes.Load()
			case strings.HasPrefix(l.Raw, "code-action"):
				c = revfl2Bulk{took: time.Since(t0), reads: reads.Load() - r0, writes: writes.Load() - w0}
			}
		}})
	return c
}

// MED: a bulk mark is quadratic in the items it marks. markMany marks one
// item at a time, and each mark rewrites the whole mark file and rebuilds
// the whole review document (Session.markAs -> store.Put, rebuild), and
// each receipt walks the snapshot (stateOf, rows: a scan of every item).
// Measured: 100 items 0.95 s, 400 items 9.5 s, all on the UI thread: "mark
// lane" on a review of a few thousand items freezes the editor for
// minutes. Linear work makes 4x the items take about 4x the time.
//
// Measured in operations first (fix-timing, 2026-11-21): one press reads
// and writes the mark file the same number of times for 400 items as for
// 100; a write and a rebuild per item made both grow with the items. The
// time ratio, which also catches a scan of every item per item, is
// wall-clock and is held only without the race detector.
func TestZZRevFL2BulkMarkIsNotQuadratic(t *testing.T) {
	loadbudget.Watch(t)
	small := revfl2BulkCost(t, 100)
	large := revfl2BulkCost(t, 400)
	t.Logf("mark lane: 100 items %v (%d reads, %d writes of the marks), 400 items %v (%d reads, %d writes)",
		small.took, small.reads, small.writes, large.took, large.reads, large.writes)
	if small.writes == 0 {
		t.Fatalf("mark lane wrote no mark for 100 items")
	}
	if large.writes > small.writes || large.reads > small.reads {
		t.Errorf("mark lane over 4x the items wrote the mark file %d times (%d for 100) and read it %d times (%d for 100): each item rewrites the mark file and rebuilds the review",
			large.writes, small.writes, large.reads, small.reads)
	}
	if raceEnabled {
		t.Skip("operations held; the time ratio is wall-clock and the race detector slows every access several times over")
	}
	if large.took > loadbudget.Budget(3*time.Second) && large.took > 7*small.took {
		t.Fatalf("mark lane over 4x the items took %.1fx the time (%v for 100, %v for 400): each item rebuilds the review and rewrites the mark file",
			float64(large.took)/float64(small.took), small.took, large.took)
	}
}
