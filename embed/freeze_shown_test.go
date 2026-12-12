package embed

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
)

// TestFreezeMassiveDiffReviewShown is the owner's case with the review
// shown (TestZZFreezeMassiveDiff's, now that a review not shown does no
// work: hidden-review gate, 2026-11-26). The person cmd-clicks into a file
// (Open), shows the review (cmd-alt-R) and scrolls it while the load runs;
// the load lands and the composite is built on screen. Every call the
// host's UI thread waits for (Frame, Event, Open, Run) stays under the
// budget (50 ms), before, while and after the review lands, at 125, 500 and
// 2000 changed files.
func TestFreezeMassiveDiffReviewShown(t *testing.T) {
	loadbudget.Watch(t)
	for _, n := range []int{125, 500, 2000} {
		t.Run(fmt.Sprintf("files=%d", n), func(t *testing.T) {
			root, head := freezeRepo(t, n, 4)
			fr := newFreezeRig(t, Options{Root: root, Base: head})
			m := fr.rec.mark()
			fr.openFile(t, "a.go")
			if d := fr.host("Run(review pane)", func() { _ = fr.ed.Run(CmdReviewPane) }); d > freezeBudget() {
				t.Errorf("Run(review pane) held the host's UI thread %v (budget %v)", d, freezeBudget())
			}
			start := time.Now()
			for !fr.composed() || !fr.idle() { // the person scrolls the review while it loads and builds
				if time.Since(start) > loadbudget.Budget(60*time.Second) {
					t.Fatalf("the review shown did not land and build in 60 s (coverage %q)", fr.coverage())
				}
				fr.scroll(5, 120)
			}
			landed := time.Since(start)
			loads, keys := 0, -1
			fr.sf.on(func(port.Client, port.Host) {
				ws := fr.ed.cl.ws.Load()
				loads, keys = ws.ReviewLoads(), ws.KeysSide()
			})
			if loads == 0 || keys != 1 {
				t.Fatalf("premise: the review shown and loaded (loads %d, keys side %d)", loads, keys)
			}
			fr.scroll(30, 300)
			fr.scroll(30, -300)
			t.Logf("n=%d changed files, review shown: loaded and built after %v; coverage %q", n, landed.Round(time.Millisecond), fr.coverage())
			fr.requireUnder(t, fmt.Sprintf("massive diff, %d files, review shown", n), m)
		})
	}
}
