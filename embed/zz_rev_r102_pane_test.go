package embed

// Review of R102 (c3fec636): the review pane shown, scrolled. The
// builder's scale tests leave the review pane behind the file (the person
// cmd-clicked into a file); here the person shows the review and scrolls
// it, at two sizes 4x apart. Every Frame stays under the budget, and the
// worst Frame does not grow with the number of changed files. Not in
// -short.

import (
	"fmt"
	"testing"
	"time"
)

func TestZZRevR102ReviewPaneShownScrolled(t *testing.T) {
	if testing.Short() {
		t.Skip("1250 and 5000 files: not in -short")
	}
	for _, n := range []int{1250, 5000} {
		t.Run(fmt.Sprintf("files=%d", n), func(t *testing.T) {
			root, head := freezeRepo(t, n, 4)
			fr := newFreezeRig(t, Options{Root: root, Base: head})
			fr.openFile(t, "a.go")
			fr.host("Run(review pane)", func() { _ = fr.ed.Run(CmdReviewPane) })
			loaded := fr.reviewIn(240 * time.Second)
			m := fr.rec.mark()
			fr.scroll(60, 300)
			fr.scroll(20, -300)
			t.Logf("n=%d: review at rest after %v", n, loaded.Round(time.Millisecond))
			fr.requireUnder(t, fmt.Sprintf("review pane shown and scrolled, %d files", n), m)
		})
	}
}
