package reviewcomp

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZPO2TintStartedAfterCloseIsCancelled: Source.Close now sets
// s.tintStop = nil after cancelling it, so the next tintCtx() (any makeTint
// after Close: an Update, Patch or Step the host still runs) makes a fresh
// context nobody cancels. Before 8dd26522a the cancelled tintBg stayed, and
// every tint made after Close started with a done context. Now a base read
// started after Close runs until its reader gives up on its own: a goroutine
// (and its read of up to TintBaseMax bytes) Close no longer stops.
//
// Promise: after Close, no tint goroutine outlives the source; a base read
// begun after Close sees a done context.
func TestZZPO2TintStartedAfterCloseIsCancelled(t *testing.T) {
	old := map[string]string{"a.txt": "one\ntwo\nthree\n", "b.txt": "uno\ndos\n"}
	doc := buildReviewDocWithDeletes(t, old, map[string]string{"a.txt": "one\nTWO\nthree\n"})
	doc2 := buildReviewDocWithDeletes(t, old, map[string]string{"a.txt": "one\nTWO\nthree\n", "b.txt": "uno\nDOS\n"})
	for _, d := range [2]*reviewdoc.Doc{doc, doc2} {
		for _, it := range d.Items {
			if fc := it.FileChange(); fc != nil {
				fc.Old.Data = nil // read through Options.Base
			}
		}
	}
	dA := view.NewDocument("one\nTWO\nthree\n", buffer.Options{})
	t.Cleanup(dA.Close)
	dB := view.NewDocument("uno\nDOS\n", buffer.Options{})
	t.Cleanup(dB.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a.txt": dA, "b.txt": dB}})

	var reads atomic.Int32
	ctxs := make(chan context.Context, 8)
	opts := tintOpts(tintTheme())
	opts.Base = &BaseText{
		Key: "k",
		Read: func(ctx context.Context, path string, max int64) ([]byte, error) {
			reads.Add(1)
			ctxs <- ctx
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	start := func() {
		src.mu.Lock()
		ts := map[*view.Document]*fileTint{}
		for d, ft := range src.tints {
			ts[d] = ft
		}
		src.mu.Unlock()
		for d, ft := range ts {
			if ft != nil {
				ft.loading(d.Buf.Snapshot())
			}
		}
	}

	src.Update(doc, opts)
	start()
	select {
	case <-ctxs: // the first read, before Close: Close cancels it
	case <-time.After(5 * time.Second):
		t.Fatal("premise: no base read started before Close")
	}
	src.Close()
	defer src.Close() // a second Close stops what the test started

	// The host goes on with the closed source (a reload landing as the tab
	// closes, with a file new to the review): a new tint and its base read.
	src.Update(doc2, opts)
	start()
	var got []context.Context
	deadline := time.After(time.Second)
collect:
	for {
		select {
		case c := <-ctxs:
			got = append(got, c)
		case <-deadline:
			break collect
		}
	}
	if len(got) == 0 {
		t.Fatal("premise: no base read after Close (Update made no new tint)")
	}
	time.Sleep(time.Second)
	live := 0
	for _, c := range got {
		if c.Err() == nil {
			live++
		}
	}
	if live > 0 {
		t.Fatalf("%d of %d base reads begun after Close still have a live context 1s on (Close cleared tintStop, so tintCtx made a new one nobody cancels): their goroutines outlive the source", live, len(got))
	}
}
