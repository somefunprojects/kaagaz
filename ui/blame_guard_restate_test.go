package ui

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
)

// Restated from TestZZBUBlamePanicRejectsStaleResultAndRecoversOnToggle
// (ui/zz_bu_guard_test.go): gates landed on blame job seq=1 posting b.res
// rather than any earlier unrelated wakeUp call (e.g. review/marks/noteEntries).
func TestZZBUBlamePanicRejectsStaleResultAndRecoversOnToggleRestate(t *testing.T) {
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	src := []byte("package a\nfunc f() {}\n")
	ms := &memStore{files: map[string][]byte{"/remote/ws/a.go": src}}

	started := make(chan struct{})
	release := make(chan struct{})
	landed := make(chan struct{})
	var calls atomic.Int32

	w, h, frameAt := openBlameWS(t, Config{
		Root:   "/remote/ws",
		Remote: true,
		Store:  ms,
		Strict: false,
		Blame: func(ctx context.Context, _ string, _ int64, _ bool, _, _ string) (*gitlist.Blame, error) {
			if calls.Add(1) == 1 {
				close(started)
				<-release
				return nil, errors.New("transient blame error")
			}
			return &gitlist.Blame{
				Head:     "1111111111111111111111111111111111111111",
				BlobID:   "2222222222222222222222222222222222222222",
				Commits:  []gitlist.BlameCommit{{}, {Hash: "1111111111111111111111111111111111111111", Author: "Recovered Author", AuthorTime: 1795176000, Summary: "recovered"}},
				Lines:    []uint32{1, 1},
				HeadText: src,
			}, nil
		},
	}, "a.go")

	var wakeOnce atomic.Bool
	w.SetWake(func() {
		w.mu.Lock()
		posted := w.blame.res != nil
		w.mu.Unlock()
		if posted && wakeOnce.CompareAndSwap(false, true) {
			close(landed)
		}
	})

	// Frame 1 registers rest; Frame 2 rests and spawns blame job seq=1.
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	frameAt(now)
	<-started

	// Frame 3: job seq=1 finishes with an error after takeBlameResult() ran
	// (so ctx.Err() == nil when its defer ran), then stepBlame panics.
	testBlameStep = func() {
		close(release)
		<-landed
		panic("blame step fault")
	}
	t.Cleanup(func() { testBlameStep = nil })
	frameAt(now)
	testBlameStep = nil

	if !w.blame.off {
		t.Fatal("blame not turned off after stepBlame panic")
	}
	if w.blameBusy() || w.Busy() {
		t.Errorf("Busy/blameBusy still true right after guarded stepBlame panic turned blame off (blameBusy=%v Busy=%v)", w.blameBusy(), w.Busy())
	}

	// Next frame while blame is off must not commit the cancelled job's error.
	frameAt(now)
	if w.blameBusy() || w.Busy() {
		t.Errorf("Busy/blameBusy still true on frame after blame turned off")
	}

	// Toggle blame back on: it must re-query and show blame, not stay blank.
	w.toggleBlame(h)
	waitBlame(t, w, now, frameAt)
	if !strings.Contains(w.blame.text, "Recovered Author") {
		t.Fatalf("after toggling blame back on following a guarded panic, blame.text = %q, want Recovered Author", w.blame.text)
	}
}
