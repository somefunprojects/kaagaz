package embed

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
)

// TestR102FrameWorkFlat: the work one call of the host's UI thread does
// (Frame, Event: rows built or painted, items read, lines laid out;
// internal/work) does not grow with the number of files. The owner's
// massive-diff case with the review shown, as TestFreezeMassiveDiffReviewShown
// plays it (open a file, show the review, scroll it while it loads and
// builds, scroll it after), then the agent writing on while the person
// holds fold-all (a write, a reload, a fold-all and a scroll a round: the
// reloads land while builds are under way, the folds while slices of
// fold-all are), at 125, 500 and 2000 changed files: the most
// any one call did at 2000 is at most a quarter over the most at 125 (and
// a few rows of the screen); the build's ticks, which its slice bounds,
// against 500, where a build first takes more than one slice. Counts, not
// time: no load makes it flake. Last, an agent reads the review whole over
// the control socket (kgz review text --all): the text is made off the
// frame, so that adds no work a frame does (ui/reviewtext.go).
func TestR102FrameWorkFlat(t *testing.T) {
	loadbudget.Watch(t)
	sizes := []int{125, 500, 2000}
	got := make([]work.Counts, len(sizes))
	for i, n := range sizes {
		t.Run(fmt.Sprintf("files=%d", n), func(t *testing.T) {
			root, head := freezeRepo(t, n, 4)
			fr := newFreezeRig(t, Options{Root: root, Base: head})
			client := fr.serveSocket(t)
			work.Start()
			defer func() { got[i] = work.Stop() }()
			fr.openFile(t, "a.go")
			fr.host("Run(review pane)", func() { _ = fr.ed.Run(CmdReviewPane) })
			start := time.Now()
			for !fr.composed() || !fr.idle() {
				if time.Since(start) > loadbudget.Budget(60*time.Second) {
					t.Fatalf("the review shown did not land and build in 60 s (coverage %q)", fr.coverage())
				}
				fr.scroll(5, 120)
			}
			fr.scroll(30, 300)
			fr.scroll(30, -300)
			loads := func() (n int) {
				fr.sf.on(func(port.Client, port.Host) { n = fr.ed.cl.ws.Load().ReviewLoads() })
				return n
			}
			before := loads()
			agent := filepath.Join(root, "a.go")
			for k := 0; k < 40; k++ {
				if err := os.WriteFile(agent, []byte(fmt.Sprintf("%s// agent %d\n", sample, k)), 0o644); err != nil {
					t.Fatal(err)
				}
				fr.host("Run(reload)", func() { _ = fr.ed.Run(CmdReviewReload) })
				fr.host("Run(fold all)", func() { _ = fr.ed.Run(CmdFoldReviewed) })
				fr.scroll(2, 120)
			}
			start = time.Now()
			for !fr.composed() || !fr.idle() {
				if time.Since(start) > 60*time.Second {
					t.Fatalf("the review did not settle in 60 s after the writes and folds (coverage %q)", fr.coverage())
				}
				fr.scroll(5, 60)
			}
			if after := loads(); after < before+2 {
				t.Fatalf("premise: the agent's writes reloaded the review (loads %d, then %d)", before, after)
			}
			if text, _ := fr.reviewTextAll(t, client()); text == "" {
				t.Error("kgz review text: no text")
			}
		})
	}
	var tab strings.Builder
	fmt.Fprintf(&tab, "most one UI call did:")
	for k, name := range work.Names {
		fmt.Fprintf(&tab, "\n  %-12s", name)
		for i := range sizes {
			fmt.Fprintf(&tab, " %6d (%d files)", got[i][k], sizes[i])
		}
	}
	t.Log(tab.String())
	const slack = 64 // a few rows of the screen
	for k, name := range work.Names {
		from := 0
		if k == work.Build {
			from = 1 // a slice's ticks are its bound once a build takes more than one (500 files)
		}
		lo, hi := got[from][k], got[len(sizes)-1][k]
		if hi > lo+lo/4+slack {
			t.Errorf("%s in one UI call grow with the files: %d at %d files, %d at %d\n%s", name, lo, sizes[from], hi, sizes[len(sizes)-1], tab.String())
		}
	}
}
