package serve

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Guard (Attack 1 + Host lead addition C): bouncing the mode
// (SetMode(ModeIndex) then SetMode(ModeGopls)) with a buffer of the editor
// unsaved and already fed never closes that unsaved buffer's overlay on the
// rest's path (run(true) / hoverRest). The mode-change block in run(true)
// raises f.gen once (+1) and a subsequent rest leaves f.gen unmoved (+0).
func TestZZRev2HoverClosesSavedGuardModeBounceUnsaved(t *testing.T) {
	t.Run("fast-bounce-two-editors-keeps-gopls-alive", func(t *testing.T) {
		r := newCsRig(t, false)
		e1, e2 := r.editor(), r.editor()
		e1.warm()
		e2.click("a.go", 6) // e2 holds the worktree folder so e1's ModeIndex does not dropOrphan

		e1.edit("a.go", csT1)
		e1.click("a.go", 6)

		// Immediate bounce back to ModeGopls before dropOverlays runs (or even if it did).
		e1.h.SetMode(front.ModeIndex)
		e1.h.SetMode(front.ModeGopls)
		// Let any async SetMode(ModeIndex) background goroutine settle before measuring the rest.
		time.Sleep(50 * time.Millisecond)

		g0, mark, c0 := e1.gen(), len(r.logLines()), r.counts()
		e1.restStep()
		time.Sleep(50 * time.Millisecond)
		closed := r.closedSince(mark)
		d := r.counts().sub(c0)
		g1 := e1.gen()

		if len(closed) != 0 || d[4] != 0 || d[3] != 0 || d[6] != 0 {
			t.Fatalf("restStep after mode bounce with a.go unsaved: closed=%v counts=%v; want 0 didClose/didOpen/didChange", closed, d)
		}
		if g1 != g0+1 {
			t.Fatalf("restStep after mode bounce: gen %d -> %d; want +1 from mode-change block", g0, g1)
		}

		// A second restStep with no further mode change leaves gen flat and closes nothing.
		mark2, c1 := len(r.logLines()), r.counts()
		e1.restStep()
		if closed2 := r.closedSince(mark2); len(closed2) != 0 || r.counts().sub(c1) != (csCounts{}) || e1.gen() != g1 {
			t.Fatalf("second restStep after mode bounce: closed=%v counts=%v gen=%d->%d; want no-op", closed2, r.counts().sub(c1), g1, e1.gen())
		}

		// Full hoverRest refuses at dirty() without closing or sending.
		if rest := e1.rest("a.go", 6); rest.text != "" || rest.why != "unsaved buffer" || rest.d != (csCounts{}) {
			t.Fatalf("hoverRest after mode bounce with a.go unsaved: %v; want silent unsaved buffer", rest)
		}
	})

	t.Run("bounce-with-non-go-unsaved-reaches-run-true-through-hoverRest", func(t *testing.T) {
		r := newCsRig(t, false)
		e1, e2 := r.editor(), r.editor()
		e1.warm()
		e2.click("a.go", 6)

		// Feed a.go, save a.go, leave notes.md unsaved so hoverRest's dirty() is false
		// and hoverRest actually invokes tr.Feed(f.run(true)) after the mode bounce.
		e1.edit("a.go", csT1)
		e1.edit("notes.md", "# unsaved\n")
		e1.click("a.go", 6)
		e1.cleanOnly("a.go", csT1)

		e1.h.SetMode(front.ModeIndex)
		e1.h.SetMode(front.ModeGopls)
		time.Sleep(50 * time.Millisecond)

		g0, mark, c0 := e1.gen(), len(r.logLines()), r.counts()
		rest := e1.rest("a.go", 6)
		closed := r.closedSince(mark)
		d := r.counts().sub(c0)
		g1 := e1.gen()

		if len(closed) != 0 || d[4] != 0 || d[3] != 0 || d[6] != 0 {
			t.Fatalf("hoverRest after mode bounce with notes.md unsaved: closed=%v counts=%v rest=%v; want 0 didClose/didOpen/didChange", closed, d, rest)
		}
		if g1 != g0+1 {
			t.Fatalf("hoverRest after mode bounce: gen %d -> %d; want +1 from mode-change block", g0, g1)
		}
	})

	t.Run("mode-off-restStep-closes-nothing", func(t *testing.T) {
		r := newCsRig(t, false)
		e := r.editor()
		e.warm()

		e.edit("a.go", csT1)
		e.click("a.go", 6)
		e.h.SetMode(front.ModeOff)
		time.Sleep(50 * time.Millisecond)

		g0, mark, c0 := e.gen(), len(r.logLines()), r.counts()
		e.restStep()
		if closed := r.closedSince(mark); len(closed) != 0 || r.counts().sub(c0) != (csCounts{}) || e.gen() != g0+1 {
			t.Fatalf("restStep in ModeOff: closed=%v counts=%v gen=%d->%d; want 0 closes, gen +1", closed, r.counts().sub(c0), g0, e.gen())
		}
	})
}

// Guard (Attack 3 window): a buffer (plain .go or non-.go symlink to .go)
// becoming unsaved AFTER f.run(true) closed saved overlays and BEFORE HoverAt
// returns is caught by hoverRest's post-answer dirty() check, returning
// ("", "unsaved buffer", nil).
func TestZZRev2HoverClosesSavedGuardUnsavedAfterRestCloseRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		link string
	}{
		{"go-file", "b.go", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCsRig(t, false)
			e := r.editor()
			e.warm()

			if tc.link != "" {
				if err := os.Symlink(tc.link, filepath.Join(r.root, tc.path)); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}

			// Create a saved overlay for a.go so f.run(true) actually closes it.
			e.staleA()

			// On the 4th unsaved() call (1=before slot, 2=in slot, 3=f.run(true),
			// 4=post-answer dirty()), mark tc.path unsaved as if the user typed
			// while HoverAt was in flight.
			e.mu.Lock()
			e.calls = 0
			e.hook = func(n int) {
				if n == 4 {
					e.bufs = []ui.Unsaved{{Path: tc.path, Text: snap(csB + "// mid-hover\n")}}
				}
			}
			e.mu.Unlock()

			rest := e.rest("a.go", 6)
			if rest.text != "" || rest.why != "unsaved buffer" || rest.err != nil {
				t.Fatalf("rest when %q became unsaved mid-hover: %v; want silent unsaved buffer", tc.path, rest)
			}
			if rest.d[4] != 1 || rest.d[3] != 0 || rest.d[6] != 0 {
				t.Fatalf("expected saved overlay a.go closed (1 didClose) and nothing opened/changed: %v", rest)
			}
		})
	}
}

// Guard (Attack 4 & Attack 1 Lost): with no unsaved buffers, run(true) closes
// every overlay in f.sent (including deleted files), raises gen once per
// successful close, leaves gen flat on no-op or failed Close, handles Lost()
// while unsaved without closing, and when e2 fed then e1 replaced then e1
// saves & rests, e2's next click re-sends e2's text.
func TestZZRev2HoverClosesSavedGuardCloseAllAndGenAccounting(t *testing.T) {
	t.Run("closes-multiple-and-deleted-gen-once-per-close", func(t *testing.T) {
		r := newCsRig(t, false)
		e := r.editor()
		e.warm()

		e.edit("a.go", csT1)
		e.edit("b.go", csB+"// unsaved-b\n")
		e.click("a.go", 6)

		// Save a.go and delete b.go on disk, clearing all unsaved buffers.
		e.clean("a.go", csT1)
		if err := os.Remove(filepath.Join(r.root, "b.go")); err != nil {
			t.Fatal(err)
		}

		g0, mark, c0 := e.gen(), len(r.logLines()), r.counts()
		e.restStep()
		time.Sleep(50 * time.Millisecond)
		closed := r.closedSince(mark)
		d := r.counts().sub(c0)
		g1 := e.gen()

		if len(closed) != 2 || d[4] != 2 || d[3] != 0 || d[6] != 0 {
			t.Fatalf("restStep with 2 saved/deleted overlays: closed=%v counts=%v; want 2 didClose, 0 open/change", closed, d)
		}
		if g1 != g0+2 {
			t.Fatalf("gen after 2 closes: %d -> %d; want +2", g0, g1)
		}

		// Subsequent no-op restStep leaves gen unchanged and sends nothing.
		c1 := r.counts()
		e.restStep()
		if r.counts().sub(c1) != (csCounts{}) || e.gen() != g1 {
			t.Fatalf("no-op restStep: counts=%v gen=%d->%d; want 0 and flat", r.counts().sub(c1), g1, e.gen())
		}
	})

	t.Run("e2-then-e1-replace-e1-rest-marks-e2-lost-and-e2-resends", func(t *testing.T) {
		r := newCsRig(t, false)
		e1, e2 := r.editor(), r.editor()
		e1.warm()

		// e2 feeds a.go first, then e1 replaces a.go in gopls.
		e2Text := strings.Replace(hoverSrc, "hi.", "e2-text.", 1)
		e2.edit("a.go", e2Text)
		e2.click("a.go", 6)
		e1.edit("a.go", csT1)
		e1.click("a.go", 6)

		// e1 saves a.go and rests: closes e1's overlay and notifies e2 via Lost().
		e1.clean("a.go", csT1)
		r1 := e1.rest("a.go", 6)
		if r1.d[4] != 1 || r1.d[3] != 0 || r1.d[6] != 0 || r1.text == "" {
			t.Fatalf("e1 rest after saving: %v; want answer and 1 didClose", r1)
		}

		// e2 still has a.go unsaved: e2's restStep drains Lost() into f.sent
		// without closing or moving gen, and e2's next click re-sends e2Text (didOpen).
		g0, c0 := e2.gen(), r.counts()
		e2.restStep()
		if d := r.counts().sub(c0); d != (csCounts{}) || e2.gen() != g0 {
			t.Fatalf("e2 restStep while a.go unsaved after Lost: counts=%v gen=%d->%d; want no-op", d, g0, e2.gen())
		}
		c1 := r.counts()
		e2.click("a.go", 6)
		if d := r.counts().sub(c1); d[3] != 1 {
			t.Fatalf("e2 next click after Lost+restStep: %v; want 1 didOpen re-sending e2Text", d)
		}
	})

	t.Run("failed-close-keeps-sent-and-flat-gen", func(t *testing.T) {
		closeErr := errors.New("refused close")
		ov := &rev2StubOv{closeErr: closeErr}
		var bufs []ui.Unsaved
		f := &feed{
			bufs: func() []ui.Unsaved { return bufs },
			ov:   ov,
			root: t.TempDir(),
		}
		bufs = []ui.Unsaved{{Path: "a.go", Text: snap(csT1)}}
		_, g1, _ := f.update()
		if g1 != 1 || ov.opens != 1 {
			t.Fatalf("update: gen=%d opens=%d; want 1, 1", g1, ov.opens)
		}
		bufs = nil
		_, g2, notes := f.run(true)
		if g2 != g1 || len(notes) == 0 || len(f.sent) != 1 {
			t.Fatalf("run(true) on close error: gen=%d->%d notes=%v sent=%d; want flat gen, note, sent kept", g1, g2, notes, len(f.sent))
		}
		ov.closeErr = nil
		_, g3, notes := f.run(true)
		if g3 != g1+1 || len(notes) != 0 || len(f.sent) != 0 {
			t.Fatalf("retry run(true): gen=%d->%d notes=%v sent=%d; want +1, no notes, sent empty", g1, g3, notes, len(f.sent))
		}
	})
}

type rev2StubOv struct {
	opens    int
	closes   int
	closeErr error
}

func (s *rev2StubOv) Open(string, int64, string) error { s.opens++; return nil }
func (s *rev2StubOv) Close(string) error {
	s.closes++
	return s.closeErr
}

// Guard (Attack 5): a click holding FedTracker.mu while hover 1 holds the
// hover slot and waits on tr.Feed(f.run(true)) and hover 2 waits on the slot
// never deadlocks; cancelling hover 2 returns promptly with context.Canceled,
// and releasing the click lets hover 1 finish cleanly.
func TestZZRev2HoverClosesSavedGuardSlotTrackerNoDeadlock(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()

	inBufs := make(chan struct{})
	releaseBufs := make(chan struct{})
	var blockNext sync.Once
	origBufs := e.f.bufs
	e.f.bufs = func() []ui.Unsaved {
		blockNext.Do(func() {
			close(inBufs)
			<-releaseBufs
		})
		return origBufs()
	}
	e.hover = hoverRest(e.l, e.f, e.tr, origBufs)

	clickDone := make(chan csClick, 1)
	go func() { clickDone <- e.click("a.go", 6) }()
	<-inBufs // click now holds tr.mu and e.f.mu

	at := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello"}
	if b, err := os.ReadFile(filepath.Join(r.root, "a.go")); err == nil {
		at.Seen = filestore.Hash(sha256.Sum256(b))
	}

	// Hover 1 acquires slot and blocks on tr.Feed(e.f.run(true)).
	h1Done := make(chan string, 1)
	go func() {
		text, _, _ := e.hover(context.Background(), at)
		h1Done <- text
	}()
	time.Sleep(30 * time.Millisecond)

	// Hover 2 blocks on slot, then cancels: must return context.Canceled without waiting for click.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	_, _, err2 := e.hover(ctx2, at)
	if !errors.Is(err2, context.DeadlineExceeded) {
		close(releaseBufs)
		t.Fatalf("hover 2 cancelled while waiting on slot: err=%v; want DeadlineExceeded", err2)
	}

	// Release click: both click and hover 1 must finish promptly.
	close(releaseBufs)
	select {
	case c := <-clickDone:
		if !c.jumped() {
			t.Fatalf("click after release: %v; want jumped", c)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("click deadlocked")
	}
	select {
	case text := <-h1Done:
		if text == "" {
			t.Fatal("hover 1 returned empty text after release")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("hover 1 deadlocked")
	}
}
