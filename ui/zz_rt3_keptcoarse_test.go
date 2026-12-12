package ui

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// Reviewer tests (rt3) for the coarse-load re-read shared by the review tab
// and the one-shot review text (refineCoarseStep).

// rt3Repo is the rt2 repository: a changed sample and 60 new files, so the
// review text has 2+ pages at FrameMax 1536.
func rt3Repo(t *testing.T) string {
	t.Helper()
	root, _ := makeGitNoFileRepo(t)
	text := SampleText
	for _, at := range []string{"// Point is", "func Dist", "func (r Rect) Center"} {
		if !strings.Contains(text, at) {
			t.Fatalf("premise: %q not in the sample", at)
		}
		text = strings.Replace(text, at, "// a line\n"+at, 1)
	}
	writeFile(t, root, Sample, text)
	for i := 0; i < 60; i++ {
		writeFile(t, root, fmt.Sprintf("pkg/file_%03d_long_item_name.go", i), fmt.Sprintf("package p\n\nfunc Func%d() int { return %d }\n", i, i))
	}
	return root
}

// TestZZRT3OneShotPagesOfOneVersionAfterKeptCoarse: the one-shot reads a
// coarse load again coarseTries times, then answers the last load coarse
// ("kept", as the tab does). The tab then keeps the pages it made
// (rtext.done); the one-shot keeps nothing, and every page ask starts a new
// ladder with fresh local counters. So when the machine is loaded through
// page 1's whole ladder (1 s, 4 s, 16 s per file) and not during page 2's
// first load, page 1 is of the coarse document and page 2 of the fine one:
// page 2 of an unchanged repository fails as "changed" (the promise "pages of
// an unchanged repo share one version" is false). The same holds with no
// change of load for a file whose diff does not end within 16 s: how far a
// diff got when its clock ran out decides its hunks, and that differs
// between two asks. Here the diff clock is a nanosecond for the loads of
// page 1's ladder (coarseTries+1) and a minute after.
func TestZZRT3OneShotPagesOfOneVersionAfterKeptCoarse(t *testing.T) {
	root := rt3Repo(t)
	var loads atomic.Int32
	wasRead := testHookTreeRead
	testHookTreeRead = func() { loads.Add(1) }
	t.Cleanup(func() { testHookTreeRead = wasRead })
	was := reviewDeadline
	reviewDeadline = func(try int) time.Duration {
		if loads.Load() < coarseTries+1 {
			return time.Nanosecond // page 1's whole ladder runs on a loaded machine
		}
		return time.Minute
	}
	t.Cleanup(func() { reviewDeadline = was })
	_, ctl := newEmptyGitWorkspace(t, root, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p1, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if n := loads.Load(); n != coarseTries+1 {
		t.Fatalf("premise: page 1 made %d loads, want %d (a ladder that ended kept-coarse)", n, coarseTries+1)
	}
	if p1.Pages < 2 {
		t.Skipf("premise: 2+ pages, got %d", p1.Pages)
	}
	p2, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 2, Version: p1.Version})
	if err != nil {
		t.Fatalf("page 2 of version %s on an unchanged repository: %v (page 1 was the kept-coarse load of its ladder; page 2's new one-shot read the repository fine)", p1.Version, err)
	}
	if p2.Version != p1.Version {
		t.Fatalf("page 2 version %s, page 1 version %s, repository unchanged", p2.Version, p1.Version)
	}
}
