package changeset

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// R117 B 3b step 2 review (Opus 5.5, reviewer): the likeness pass that
// runs beside a load.

// zzLikeSide is n files of lines lines each, every file distinct but of
// one size (so no pair is ruled out by size alone and every pair is
// scored), named prefix0000...; salt changes every byte's line.
func zzLikeSide(prefix, salt string, n, lines int) []candidate {
	out := make([]candidate, n)
	for i := range n {
		var b strings.Builder
		for l := range lines {
			fmt.Fprintf(&b, "%s %s %05d %06d\n", prefix, salt, i, l)
		}
		out[i] = candidate{path: fmt.Sprintf("%s%04d.txt", prefix, i), e: Entry{Data: []byte(b.String())}}
	}
	return out
}

func zzPassesRunning() int {
	buf := make([]byte, 16<<20)
	buf = buf[:runtime.Stack(buf, true)]
	return strings.Count(string(buf), "review/likeness.Pairs(")
}

// A load that a newer load supersedes (the disk changed: an agent
// writes) leaves its pass running for up to likeWait, and the newer load
// starts its own: N loads while an agent writes are N passes at once,
// each a core and every candidate's bytes, for up to a minute. At most
// one pass should run (the older one stopped, or the same input waited
// for, not started again).
func TestZZR117b3b2SupersededPassKeepsRunning(t *testing.T) {
	const n, lines = 300, 2000 // 90,000 pairs: above syncLikePairs, beside the load
	if n*n <= syncLikePairs {
		t.Fatal("premise: the pass must run beside the load")
	}
	dsts := zzLikeSide("new/g", "d", n, lines)
	var jobs []*likeJob
	for k := range 3 { // three loads, the disk changing between them
		srcs := zzLikeSide("old/f", fmt.Sprint("s", k), n, lines)
		jobs = append(jobs, startLike(srcs, dsts, 1<<30))
	}
	time.Sleep(200 * time.Millisecond)
	running := zzPassesRunning()
	for _, j := range jobs {
		<-j.done
	}
	if running > 1 {
		t.Errorf("%d likeness passes run at once after 3 loads; want at most 1", running)
	}
}
