package embed

import (
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
)

// Mailbox landing #1, design §5: what New costs the host's thread, New to
// ready, the first Open to EvOpened, and the frames' work meanwhile (work
// counts, the most one Frame or Event did). It logs (go test -v -run
// TestMailboxMeasure); it asserts nothing.
func TestMailboxMeasure(t *testing.T) {
	const n = 15
	var newT, readyT, openT []time.Duration
	var most work.Counts
	for range n {
		root := localRoot(t)
		work.Start()
		start := time.Now()
		r := newRig(t, Options{Root: root, StateDir: t.TempDir()})
		newT = append(newT, time.Since(start))
		<-r.ed.ready
		readyT = append(readyT, time.Since(start))
		at := time.Now()
		r.open("a.go", Lines{})
		openT = append(openT, time.Since(at))
		c := work.Stop()
		for k := range c {
			most[k] = max(most[k], c[k])
		}
	}
	med := func(d []time.Duration) time.Duration { slices.Sort(d); return d[len(d)/2] }
	t.Logf("median of %d: New on the host's thread %v; New to ready %v; first Open to EvOpened %v; most work in one Frame or Event %v (%v)",
		n, med(newT), med(readyT), med(openT), most, work.Names)
}
