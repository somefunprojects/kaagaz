package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Guard tests for behaviours checked during review of 73a5be213 that hold.

type revPTACountHost struct {
	testHost
	invals atomic.Int32
}

func (h *revPTACountHost) Invalidate() { h.invals.Add(1) }

// Guard (Q1): gitHeard does not set w.rv.git.pressed when a press or key goes
// to the close prompt while git's list is up.
func TestZZRevPromptTakesAllGuardGitHeardUnderPrompt(t *testing.T) {
	r := newGitRig(t, nil, func(root string) {
		writeFile(t, root, Sample, SampleText+"// edited\n")
	})
	r.w.Run(r.s.h, CmdReviewPane)
	r.s.until("git list up", func() bool { return r.w.gitUp() })
	r.w.setFocus(r.s.h, paneRight)
	r.s.frame()
	if !r.w.gitUp() || !r.w.gitFocused() {
		t.Fatalf("premise: gitUp=%v gitFocused=%v", r.w.gitUp(), r.w.gitFocused())
	}
	r.w.FileEditor().TextInput().ReplaceText(0, 0, "unsaved\n")
	r.w.OpenCloseModal(r.s.h, CloseQuit, nil, nil)
	r.s.frame()
	if !r.w.CloseModalOpen() || r.w.rv.git.pressed {
		t.Fatalf("premise: modal=%v pressed=%v", r.w.CloseModalOpen(), r.w.rv.git.pressed)
	}
	in := r.w.reviewRect()
	p := port.Point{X: in.Min.X + 40, Y: in.Min.Y + 40}
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonPrimary})
	if r.w.rv.git.pressed {
		t.Fatal("press on close prompt set git.pressed behind it")
	}
	r.w.Event(r.s.h, port.Stroke{Key: port.KeyDown})
	if r.w.rv.git.pressed {
		t.Fatal("key on close prompt set git.pressed behind it")
	}
}

// Guard (Q2b): a landing that became ready while the prompt was up is NOT
// stranded after Cancel; Cancel's syncFocus invalidates the host and driving
// Frame only on explicit Invalidate/wake lands the step cleanly once.
func TestZZRevPromptTakesAllGuardLandingNotStrandedOnCancel(t *testing.T) {
	for _, how := range []string{"esc", "click_cancel"} {
		t.Run(how, func(t *testing.T) {
			r, release := ptaWalkWaiting(t)
			var h revPTACountHost
			var wakes atomic.Int32
			r.w.SetWake(func() { wakes.Add(1) })
			now := time.Now()
			frame := func() {
				now = now.Add(16 * time.Millisecond)
				r.w.Frame(&h, port.FrameInfo{Now: now, Size: r.s.size, Scale: 2}, r.s.c, testShaper{W: 8})
			}
			frame() // install &h as w.host while prompt is up
			release()
			// Drain until the base read is finished and patched, still under the prompt.
			for end := time.Now().Add(10 * time.Second); r.w.Busy() || r.w.codeBuilding() || r.w.Queued(); {
				if time.Now().After(end) {
					t.Fatal("timed out waiting for base read under prompt")
				}
				frame()
				time.Sleep(2 * time.Millisecond)
			}
			// Run a couple frames to stamp msgAt and confirm quiet idle under prompt.
			frame()
			frame()
			h.invals.Store(0)
			wakes.Store(0)
			frame()
			if h.invals.Load() != 0 || wakes.Load() != 0 {
				t.Fatalf("held landing asked for frames while prompt was up: invals=%d wakes=%d", h.invals.Load(), wakes.Load())
			}
			// Cancel the prompt with NO further input.
			switch how {
			case "esc":
				r.w.Event(&h, port.Stroke{Key: port.KeyEscape})
			case "click_cancel":
				b := r.w.modal.btn[2]
				mid := port.Point{X: (b.Min.X + b.Max.X) / 2, Y: (b.Min.Y + b.Max.Y) / 2}
				r.w.Event(&h, port.PointerEvent{Kind: port.PointerPress, Pos: mid, Clicks: 1, Button: port.ButtonPrimary})
				r.w.Event(&h, port.PointerEvent{Kind: port.PointerRelease, Pos: mid, Button: port.ButtonPrimary})
			}
			if r.w.CloseModalOpen() {
				t.Fatal("premise: prompt still open")
			}
			// Drive Frame ONLY when the workspace itself asked via Invalidate or wake.
			ran := 0
			for ran < 10 && (h.invals.Swap(0) > 0 || wakes.Swap(0) > 0) {
				frame()
				ran++
			}
			if ran == 0 {
				t.Fatal("Cancel did not request a frame; held landing was stranded")
			}
			if r.w.rv.code.landAfter != nil || r.w.rv.here == nil || r.w.Message() != ptaLanded {
				t.Fatalf("after %d requested frames, held landing did not land: waiting=%v here=%v msg=%q",
					ran, r.w.rv.code.landAfter != nil, r.w.rv.here != nil, r.w.Message())
			}
		})
	}
}

// Guard (Q2a, Q2d): Save all that leaves files keeps the prompt and the wait;
// Save all that succeeds drops the wait; settleModal drops the wait; opening,
// cancelling, and reopening the prompt lands the held step exactly once.
func TestZZRevPromptTakesAllGuardEndModalAndReopen(t *testing.T) {
	t.Run("save_all_leaves_files_keeps_wait", func(t *testing.T) {
		r, release := ptaWalkWaiting(t)
		// Remove other.txt on disk so it enters DiskConflict and Save all refuses, keeping the prompt open.
		p := filepath.Join(r.root, "other.txt")
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		r.w.FileEditor().Doc.CheckDisk()
		r.s.until("disk conflict", func() bool { return r.w.FileEditor().Doc.DiskConflict() })
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEnter})
		r.s.until("save all finished", func() bool { return r.w.modal != nil && !r.w.modal.busy && len(r.w.modal.left) > 0 })
		if r.w.rv.code.landAfter == nil {
			t.Fatal("Save all that left files dropped the walk's waiting landing")
		}
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		release()
		r.s.until("the step landed", func() bool { return !r.w.Busy() && r.w.rv.code.landAfter == nil })
		r.frames()
		if r.w.rv.here == nil || r.w.Message() != ptaLanded {
			t.Fatalf("after Cancel following failed Save all, step did not land: here=%v msg=%q", r.w.rv.here != nil, r.w.Message())
		}
	})

	t.Run("save_all_succeeds_drops_wait", func(t *testing.T) {
		r, release := ptaWalkWaiting(t)
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyRune, Rune: 'S', Mods: port.ModCmd})
		r.s.until("modal ended", func() bool { return !r.w.CloseModalOpen() })
		if r.w.rv.code.landAfter != nil {
			t.Fatal("cmd-S Save all that succeeded left landAfter waiting")
		}
		release()
		r.s.until("read landed", func() bool { return !r.w.Busy() })
		r.frames()
		if r.w.rv.here != nil || r.w.Message() == ptaLanded {
			t.Fatalf("step landed after Save all: here=%v msg=%q", r.w.rv.here != nil, r.w.Message())
		}
	})

	t.Run("settle_modal_drops_wait", func(t *testing.T) {
		r := newGitOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
		t.Cleanup(release)
		r.w.Run(r.s.h, CmdCallNext)
		<-started
		// Open a waiting-only modal (clean doc -> needsAnswer == false):
		// settleModal ends it automatically on the next frame with OutcomeSaved.
		r.w.OpenCloseModal(r.s.h, CloseQuit, []*view.Document{r.w.FileEditor().Doc}, nil)
		if !r.w.CloseModalOpen() || r.w.modal.needsAnswer {
			t.Fatal("premise: expected waiting-only modal")
		}
		r.s.frame()
		if r.w.CloseModalOpen() {
			t.Fatal("premise: settleModal did not end waiting-only modal")
		}
		if r.w.rv.code.landAfter != nil {
			t.Fatal("settleModal left landAfter waiting")
		}
		release()
		r.s.until("read landed", func() bool { return !r.w.Busy() })
		r.frames()
		if r.w.rv.here != nil || r.w.Message() == ptaLanded {
			t.Fatalf("step landed after settleModal: here=%v msg=%q", r.w.rv.here != nil, r.w.Message())
		}
	})

	t.Run("open_cancel_reopen_cancel_lands_once", func(t *testing.T) {
		r, release := ptaWalkWaiting(t)
		// Release read under first prompt, cancel, reopen before next frame, then cancel again.
		release()
		r.s.until("read ready under prompt", func() bool { return !r.w.Busy() && !r.w.codeBuilding() })
		r.frames()
		if r.w.rv.here != nil || r.w.rv.code.landAfter == nil {
			t.Fatal("premise: landed under first prompt")
		}
		r.w.TestAnswerCloseModal(ChooseCancel)
		// Reopen immediately before any frame runs.
		r.w.OpenCloseModal(r.s.h, CloseQuit, nil, nil)
		r.frames()
		if r.w.rv.here != nil || r.w.rv.code.landAfter == nil {
			t.Fatal("landed under second prompt")
		}
		// Wrap landAfter to verify it runs exactly once.
		orig := r.w.rv.code.landAfter
		calls := 0
		r.w.rv.code.landAfter = func(h port.Host) {
			calls++
			orig(h)
		}
		r.w.TestAnswerCloseModal(ChooseCancel)
		r.frames()
		if calls != 1 || r.w.rv.here == nil || r.w.Message() != ptaLanded {
			t.Fatalf("after second Cancel: calls=%d here=%v msg=%q", calls, r.w.rv.here != nil, r.w.Message())
		}
	})
}

// Guard (Q1): an open find input slot or comment box behind the close prompt
// is not closed or edited by inputs on the prompt.
func TestZZRevPromptTakesAllGuardOverlaysBehindUntouched(t *testing.T) {
	t.Run("input_slot", func(t *testing.T) {
		r := newDefRig(t)
		r.w.Run(r.h, CmdFind)
		r.frame()
		if r.w.inp == nil {
			t.Fatal("premise: find slot not open")
		}
		r.w.TextInput().ReplaceText(0, 0, "abc")
		r.frame()
		ptaPromptOver(t, r.w, r.h, r.w.cur.doc)
		r.frame()
		for _, k := range ptaKinds {
			ptaSend(r.w, r.h, k)
		}
		r.frame()
		if r.w.inp == nil {
			t.Fatal("input on close prompt closed find input slot behind it")
		}
		if got := r.w.inp.ed.Doc.Buf.Snapshot().Text().String(); got != "abc" {
			t.Fatalf("input on close prompt edited find slot text: got %q, want %q", got, "abc")
		}
	})

	t.Run("comment_box", func(t *testing.T) {
		r := newDefRig(t)
		r.w.Run(r.h, CmdComment)
		r.frame()
		if r.w.comp == nil {
			t.Fatal("premise: comment box not open")
		}
		r.w.TextInput().ReplaceText(0, 0, "note")
		r.frame()
		ptaPromptOver(t, r.w, r.h, r.w.cur.doc)
		r.frame()
		for _, k := range ptaKinds {
			ptaSend(r.w, r.h, k)
		}
		r.frame()
		if r.w.comp == nil {
			t.Fatal("input on close prompt closed comment box behind it")
		}
		if got := r.w.comp.ed.Doc.Buf.Snapshot().Text().String(); got != "note" {
			t.Fatalf("input on close prompt edited comment box text: got %q, want %q", got, "note")
		}
	})
}

// Guard (Q3, Q4): with no prompt up, right-click menu closing key and cmd-W
// opening the prompt on a dirty tab still count as inputs and cancel waiting
// landings / undo highlights.
func TestZZRevPromptTakesAllGuardNoPromptAndOpenPrompt(t *testing.T) {
	t.Run("right_click_menu_key_still_counts", func(t *testing.T) {
		r := newDefRig(t)
		at := r.point("Helper")
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1, Button: port.ButtonSecondary})
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at, Button: port.ButtonSecondary})
		r.frame()
		if !r.w.dropdown.isMenu() {
			t.Fatal("premise: menu not open")
		}
		keys, touches := r.w.keys, r.w.touches
		r.w.Event(r.h, port.Stroke{Key: port.KeyDown})
		if r.w.dropdown.isMenu() || r.w.keys != keys+1 || r.w.touches != touches+1 {
			t.Fatalf("menu closing key with no prompt: menu=%v keys=%d->%d touches=%d->%d",
				r.w.dropdown.isMenu(), keys, r.w.keys, touches, r.w.touches)
		}
	})

	t.Run("cmd_w_opening_prompt_still_counts_and_cancels", func(t *testing.T) {
		r := newGitOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
		t.Cleanup(release)
		r.w.Run(r.s.h, CmdCallNext)
		<-started
		r.w.FileEditor().TextInput().ReplaceText(0, 0, "unsaved\n")
		r.s.frame()
		// Switch focus to dirty file tab right before cmd-W (a frame with
		// landAfter waiting on diffWaiting re-focuses the review via landPlace).
		r.w.setFocus(r.s.h, paneLeft)
		keys, touches := r.w.keys, r.w.touches
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyRune, Rune: 'W', Mods: port.ModCmd})
		if !r.w.CloseModalOpen() {
			t.Fatalf("premise: cmd-W on dirty tab did not open close prompt (msg=%q)", r.w.Message())
		}
		if r.w.keys != keys+1 || r.w.touches != touches+1 || r.w.rv.code.landAfter != nil {
			t.Fatalf("cmd-W opening prompt: keys=%d->%d touches=%d->%d waiting=%v",
				keys, r.w.keys, touches, r.w.touches, r.w.rv.code.landAfter != nil)
		}
		if strings.HasSuffix(r.w.Message(), " · loading…") {
			t.Fatalf("cmd-W left loading message: %q", r.w.Message())
		}
	})

	t.Run("secondary_click_on_prompt_changes_nothing_behind", func(t *testing.T) {
		r, _ := ptaWalkWaiting(t)
		before := ptaNow(r.w)
		in := r.w.reviewRect()
		p := port.Point{X: in.Min.X + 40, Y: in.Min.Y + 40}
		r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
		r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonSecondary})
		if after := ptaNow(r.w); after != before {
			t.Fatalf("right-click on close prompt changed behind it:\n before %+v\n after  %+v", before, after)
		}
	})
}
