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

// Reviewer tests (rt2) for the one-shot review text with no file open, after
// the round-2 change (no list-only stage, the loader joined).

// TestZZRT2OneShotPagesOfOneVersionUnderLoad: every page ask is a new
// one-shot build, and a build gives each file's diff a bounded time on the
// clock (reviewDeadline(0), 1 s). On a loaded machine one build's diff runs
// out of time and is coarse (other hunks, other items) while the next
// build's is not: page 1 and page 2 of an unchanged repository are then of
// two versions and `kgz review text --all` with no file open fails as
// "changed". The tab never shows such a load: it reads a coarse load again
// with more time before showing it (refineCoarse, coarseTries) and keeps the
// pages it made (rtext.done). Here the first build's clock runs out at once
// (the first call of reviewDeadline gets a nanosecond); every later call has
// a minute, so a one-shot that reads a coarse load again, as the tab does,
// passes.
func TestZZRT2OneShotPagesOfOneVersionUnderLoad(t *testing.T) {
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
	var calls atomic.Int32
	was := reviewDeadline
	reviewDeadline = func(try int) time.Duration {
		if calls.Add(1) == 1 && try == 0 {
			return time.Nanosecond // this build's diff is kept off the processor past its time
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
	if p1.Pages < 2 {
		t.Skipf("premise: 2+ pages, got %d", p1.Pages)
	}
	p2, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 2, Version: p1.Version})
	if err != nil {
		t.Fatalf("page 2 of version %s on an unchanged repository: %v (page 1 was built from a load whose diff ran out of its clock and was not read again; the tab reads such a load again before showing it)", p1.Version, err)
	}
	if p2.Version != p1.Version {
		t.Fatalf("page 2 version %s, page 1 version %s, repository unchanged", p2.Version, p1.Version)
	}
}

// TestZZRT2OneShotAnswersOnTimeAfterCancel: the one-shot joins its loader
// before answering, and the loader's stages after the change set is read
// (ledger.Build, gounits.SplitWith, reviewdoc.Open, nameChange,
// itemsByName, nextCallOrder) take no context. An ask cancelled (or past its
// deadline) while they run is answered only when they end: with 2000 new Go
// files (40 functions each) that is about 1.3 s after the cancel on this Mac,
// growing with the change. The caller gets "review text cancelled" late. Here
// the ask is cancelled the moment the change set is read; the answer must
// come within 300 ms (a one-shot whose late stages stop on its context, as
// the change set load does, passes).
func TestZZRT2OneShotAnswersOnTimeAfterCancel(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	var b strings.Builder
	for j := 0; j < 40; j++ {
		fmt.Fprintf(&b, "func F%d(x int) int {\n\tif x > %d {\n\t\treturn x * %d\n\t}\n\treturn x + %d\n}\n\n", j, j, j, j)
	}
	body := b.String()
	for i := 0; i < 2000; i++ {
		writeFile(t, root, fmt.Sprintf("gen/p%03d/f%d.go", i/50, i), "package p\n\n"+strings.ReplaceAll(body, "func F", fmt.Sprintf("func G%d_", i)))
	}
	_, ctl := newEmptyGitWorkspace(t, root, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var cancelledAt atomic.Int64
	was := testHookTreeRead
	testHookTreeRead = func() {
		cancelledAt.Store(time.Now().UnixNano())
		cancel()
	}
	t.Cleanup(func() { testHookTreeRead = was })
	_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	end := time.Now()
	at := cancelledAt.Load()
	if at == 0 {
		t.Fatalf("premise: the change set was never read (err %v)", err)
	}
	if err == nil {
		t.Fatal("a cancelled ask answered success")
	}
	if late := end.Sub(time.Unix(0, at)); late > 300*time.Millisecond {
		t.Fatalf("the ask was answered %v after it was cancelled (%v): the joined loader's late stages do not stop on the ask's context", late.Round(time.Millisecond), err)
	}
}
