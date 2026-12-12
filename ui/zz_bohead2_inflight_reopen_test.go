package ui

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
)

// TestZZBohead2InFlightReopenNotCancelled: stepBlameIn checks b.runLook != w.chgLook
// and b.runReloads != t.chg.reloads before skipping a running HEAD-check job, but
// does not track or check b.runOpened != t.blameOpen. When a file is closed and
// reopened without cancelling the in-flight job (split tab close+reopen, or a
// held buffer closed+reopened before an intervening frame, where sameFile stays
// true), the stale in-flight call is never cancelled on rest and the fresh HEAD
// check never starts while it remains in flight.
func TestZZBohead2InFlightReopenNotCancelled(t *testing.T) {
	t.Run("SplitTabStaleCallNotCancelled", func(t *testing.T) {
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		h1 := "1111111111111111111111111111111111111111"
		b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		h2 := "2222222222222222222222222222222222222222"

		var callNum atomic.Int32
		started1 := make(chan struct{})
		release1 := make(chan struct{})
		var releaseOnce sync.Once
		unlock := func() { releaseOnce.Do(func() { close(release1) }) }
		t.Cleanup(unlock)

		var cancelled1 atomic.Bool
		var mu sync.Mutex
		curHead, curBlob := h1, b1
		curBlame := boheadBlame(h1, b1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, v1)

		ms := newMemStore(map[string]string{"/remote/ws/a.go": v1})
		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{
			Root:   "/remote/ws",
			Remote: true,
			Layout: LayoutFile,
			Store:  ms,
			Blame: func(ctx context.Context, path string, _ int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error) {
				n := callNum.Add(1)
				mu.Lock()
				snapBlame := *curBlame
				snapHead, snapBlob := curHead, curBlob
				mu.Unlock()
				if n == 1 {
					close(started1)
					select {
					case <-ctx.Done():
						cancelled1.Store(true)
						return nil, ctx.Err()
					case <-release1:
						return &snapBlame, nil
					}
				}
				if prevHead == snapHead && prevBlob == snapBlob {
					return &gitlist.Blame{Head: snapHead, BlobID: snapBlob, Unchanged: true}, nil
				}
				return &snapBlame, nil
			},
		}, "a.go")
		frameAt(now)
		if v := w.reviewTab(); v != nil {
			w.closeReview(h, w.whereIs(v), v)
			frameAt(now)
		}

		if !w.Run(h, CmdTabSplit) {
			t.Fatal("setup: CmdTabSplit returned false")
		}
		frameAt(now)
		ed := w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now) // starts call 1 (opened=2)
		select {
		case <-started1:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: call 1 never started")
		}

		// Close split tab while call 1 is in flight (paneLeft keeps a.go focused,
		// so sameFile stays true and cancelBlame does not run), amend HEAD, reopen.
		w.Run(h, CmdTabClose)
		frameAt(now)
		mu.Lock()
		curHead = h2
		curBlame = boheadBlame(h2, b1, "Bob", "commit-2-amended", []uint32{1, 1, 1, 1}, v1)
		mu.Unlock()

		if !w.Run(h, CmdTabSplit) {
			t.Fatal("reopen CmdTabSplit returned false")
		}
		frameAt(now)
		ed = w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)

		deadline := time.Now().Add(300 * time.Millisecond)
		for time.Now().Before(deadline) {
			frameAt(now)
			if strings.Contains(w.blame.text, "commit-2-amended") {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("stale in-flight blame not cancelled on reopen: cancelled1=%v calls=%d blame=%q, want commit-2-amended",
				cancelled1.Load(), callNum.Load(), w.blame.text)
		}
	})

	t.Run("HeldBufSameFrameReopenKeepsOlderHead", func(t *testing.T) {
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		h1 := "1111111111111111111111111111111111111111"
		h2 := "2222222222222222222222222222222222222222"
		h3 := "3333333333333333333333333333333333333333"
		b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

		var callNum atomic.Int32
		started2 := make(chan struct{})
		release2 := make(chan struct{})
		var releaseOnce sync.Once
		unlock := func() { releaseOnce.Do(func() { close(release2) }) }
		t.Cleanup(unlock)

		var cancelled2 atomic.Bool
		var mu sync.Mutex
		curHead, curBlob := h1, b1
		curBlame := boheadBlame(h1, b1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, v1)

		ms := newMemStore(map[string]string{
			"/remote/ws/a.go":     v1,
			"/remote/ws/other.go": "package p\n",
		})
		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{
			Root:   "/remote/ws",
			Remote: true,
			Store:  ms,
			Blame: func(ctx context.Context, path string, _ int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error) {
				n := callNum.Add(1)
				mu.Lock()
				snapBlame := *curBlame
				snapHead, snapBlob := curHead, curBlob
				mu.Unlock()
				if n == 2 {
					close(started2)
					select {
					case <-ctx.Done():
						cancelled2.Store(true)
						return nil, ctx.Err()
					case <-release2:
						return &snapBlame, nil
					}
				}
				if prevHead == snapHead && prevBlob == snapBlob {
					return &gitlist.Blame{Head: snapHead, BlobID: snapBlob, Unchanged: true}, nil
				}
				return &snapBlame, nil
			},
		}, "a.go")
		frameAt(now)
		waitOpen := func(name string) {
			if err := w.Open(h, name, nil); err != nil {
				t.Fatal(err)
			}
			for w.Busy() {
				time.Sleep(2 * time.Millisecond)
				frameAt(now)
			}
			frameAt(now)
		}
		waitOpen("other.go")
		if err := w.OpenMultibuffer(h, []string{"a.go:1-2"}); err != nil {
			t.Fatal(err)
		}
		for w.Busy() {
			time.Sleep(2 * time.Millisecond)
			frameAt(now)
		}
		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: initial blame = %q, want commit-1", w.blame.text)
		}

		// Close and reopen held a.go without an intervening frame: t and t.ed are
		// reused so aim == b.aim and b.text keeps commit-1 while call 2 runs.
		w.Run(h, CmdTabClose)
		mu.Lock()
		curHead = h2
		curBlame = boheadBlame(h2, b1, "Bob", "commit-2", []uint32{1, 1, 1, 1}, v1)
		mu.Unlock()
		if err := w.Open(h, "a.go", nil); err != nil {
			t.Fatal(err)
		}
		frameAt(now) // starts call 2 (opened=2)
		select {
		case <-started2:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: call 2 never started")
		}

		// While call 2 is still in flight, close, amend HEAD to commit-3, reopen again.
		w.Run(h, CmdTabClose)
		mu.Lock()
		curHead = h3
		curBlame = boheadBlame(h3, b1, "Carol", "commit-3", []uint32{1, 1, 1, 1}, v1)
		mu.Unlock()
		if err := w.Open(h, "a.go", nil); err != nil {
			t.Fatal(err)
		}

		deadline := time.Now().Add(300 * time.Millisecond)
		for time.Now().Before(deadline) {
			frameAt(now)
			if strings.Contains(w.blame.text, "commit-3") {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if !strings.Contains(w.blame.text, "commit-3") {
			t.Errorf("same-frame held reopen left stale call running and older HEAD shown: cancelled2=%v calls=%d blame=%q, want commit-3",
				cancelled2.Load(), callNum.Load(), w.blame.text)
		}
	})
}
