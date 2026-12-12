package reviewcomp

import (
	"fmt"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// r117bcDeletedReload loads a review of n deleted files, has every copy's
// document made (as scrolling through them, or anything that calls
// EnsureDoc, does), then times a reload of the same change (a new document
// of it, as a save elsewhere makes).
func r117bcDeletedReload(t *testing.T, n int) time.Duration {
	t.Helper()
	old, now := map[string]string{}, map[string]string{}
	for i := range n {
		name := fmt.Sprintf("d/f%05d.txt", i)
		old[name] = fmt.Sprintf("gone %d one\ngone %d two\n", i, i)
		now[name] = "\x00gone"
	}
	old["keep.txt"], now["keep.txt"] = "k\n", "k\n"
	doc1 := buildReviewDocWithDeletes(t, old, now)
	doc2 := buildReviewDocWithDeletes(t, old, now)
	src := New(&memBuffers{docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	o := tintOpts(tintTheme())
	o.MaxFiles = 64
	src.Update(doc1, o)
	snap := src.Current()
	made := 0
	for i := range snap.Len() {
		if x := snap.Item(i); x.Text != nil && x.Text.Doc == nil && x.Text.EnsureDoc != nil {
			if x.Text.EnsureDoc() != nil {
				made++
			}
		}
	}
	if len(src.tints) < n {
		t.Fatalf("premise: %d tints after making %d copies of %d deleted files", len(src.tints), made, n)
	}
	for deadline := time.Now().Add(10 * time.Second); src.TintsBusy() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if src.TintsBusy() {
		t.Fatal("premise: tints still busy")
	}
	// (edited, flake pair) the reload's CPU time, not its wall time (which
	// takes in what the machine gives others: 3.2 ms at 600 alone, best of
	// three, against 15-47 ms at 2400), the best of seven
	best := time.Duration(1 << 62)
	for i := range 7 {
		runtime.GC()
		c0 := r117bcCPU()
		src.Update([]*reviewdoc.Doc{doc2, doc1}[i%2], o)
		best = min(best, r117bcCPU()-c0)
	}
	return best
}

// r117bcCPU is the CPU time the process has had (user and system).
func r117bcCPU() time.Duration {
	var r syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r); err != nil {
		panic(err)
	}
	return time.Duration(r.Utime.Nano() + r.Stime.Nano())
}

// BIG (cost, Q7). bindCopy looks for a copy's document by a walk over every
// tint, twice (findCopyDoc over b.tints and s.tints, again in copyDocTint),
// and priorTint walks s.tints once more: per copy, O(tints). With every
// deleted file's copy made, a reload is O(copies²) on the UI goroutine,
// outside the tick budget (ticks count tickCopy, not the walks). Four times
// the files should cost about four times the reload, not sixteen.
func TestZZR117BCReloadCostLinearInDeletedCopies(t *testing.T) {
	small := r117bcDeletedReload(t, 600)
	big := r117bcDeletedReload(t, 2400)
	ratio := float64(big) / float64(small)
	t.Logf("reload with 600 deleted copies: %v; 2400: %v CPU; ratio %.1f", small, big, ratio)
	// (edited, flake pair) 6, was 8: in CPU time linear is 4.3-4.4 and one
	// walk over every tint per copy put back is 8.1-9.3
	if ratio > 6 {
		t.Fatalf("reload cost grows as copies² (600: %v, 2400: %v CPU, ratio %.1f; linear is ~4)", small, big, ratio)
	}
}
