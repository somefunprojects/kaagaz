package embed

// Review of R102 (c3fec636): the review at 5000 changed files (20000
// items), 2.5x the builder's largest. The promise: no Frame and no
// host-thread call does work that grows with the number of changed files.
// Beyond the load, the person's whole-review keys (fold all, open all)
// and every frame while items are folded (foldNotes walks the folds each
// poll) are measured too. Not in -short (it makes 5000 files).

import (
	"testing"
	"time"
)

func TestZZRevR102MassiveDiff5000(t *testing.T) {
	if testing.Short() {
		t.Skip("5000 files: not in -short")
	}
	root, head := freezeRepo(t, 5000, 4)
	fr := newFreezeRig(t, Options{Root: root, Base: head})
	m := fr.rec.mark()
	fr.openFile(t, "a.go")
	loaded := fr.reviewIn(240 * time.Second)
	fr.scroll(30, 300)
	fr.scroll(30, -300)
	t.Logf("n=5000: review at rest after %v; coverage %q", loaded.Round(time.Millisecond), fr.coverage())
	fr.requireUnder(t, "massive diff, 5000 files", m)

	// the whole review folded, then the person scrolls and types in a file
	m = fr.rec.mark()
	fr.host("Run(review pane)", func() { _ = fr.ed.Run(CmdReviewPane) })
	fr.host("Run(fold all)", func() { _ = fr.ed.Run(CmdFoldCloseAll) })
	fr.reviewIn(60 * time.Second)
	fr.scroll(30, 300)
	fr.host("Run(file pane)", func() { _ = fr.ed.Run(CmdFilePane) })
	for i := 0; i < 30; i++ {
		fr.sf.typeText("x")
		time.Sleep(8 * time.Millisecond)
	}
	fr.requireUnder(t, "fold all at 5000 files, then scroll and type", m)

	m = fr.rec.mark()
	fr.host("Run(review pane)", func() { _ = fr.ed.Run(CmdReviewPane) })
	fr.host("Run(open all)", func() { _ = fr.ed.Run(CmdFoldOpenAll) })
	fr.reviewIn(60 * time.Second)
	fr.scroll(30, 300)
	fr.requireUnder(t, "open all at 5000 files", m)

	m = fr.rec.mark()
	fr.host("Run(reload)", func() { _ = fr.ed.Run(CmdReviewReload) })
	fr.reviewIn(120 * time.Second)
	fr.scroll(30, 300)
	fr.requireUnder(t, "cmd-R at 5000 files", m)
}
