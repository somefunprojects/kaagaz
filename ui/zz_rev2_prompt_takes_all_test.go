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

// Guard tests for the round-2 fix pass (73a5be213..b3e0c911c):
//   - modalRepeat vs heldKeyEvent equivalence and edge cases (ui/frame.go)
//   - endModal's narrowed land-wait drop across CloseWhy x OutcomeKind,
//     CloseTab on another tab vs the review tab, failed Save all, and
//     landing once without further input (ui/closemodal.go)

func TestZZRev2PromptTakesAllGuardModalRepeatMatchesHeldKey(t *testing.T) {
	t.Run("modifier_let_go_other_mods_and_case", func(t *testing.T) {
		r := newDefRig(t)
		finish := defPhases[0].start(r)
		ptaPromptOver(t, r.w, r.h, r.w.cur.doc)
		r.frame()
		beforeText := r.w.FileEditor().Doc.Buf.Snapshot().Text().String()
		keys, touches := r.w.keys, r.w.touches

		// Answer Save all with cmd-s and keep the physical key down.
		r.w.Event(r.h, port.Stroke{Key: port.KeyRune, Rune: 's', Mods: port.ModCmd})
		r.until("Save all ended prompt", func() bool { r.frame(); return !r.w.CloseModalOpen() })
		if !r.w.keyDown || !r.w.modalHeld {
			t.Fatalf("premise: keyDown=%v modalHeld=%v", r.w.keyDown, r.w.modalHeld)
		}

		// Repeats with modifier let go (plain 's'), different modifiers, and uppercase 'S'.
		for _, rep := range []port.Stroke{
			{Key: port.KeyRune, Rune: 's'},
			{Key: port.KeyRune, Rune: 'S', Mods: port.ModCtrl | port.ModShift},
			{Key: port.KeyRune, Rune: 'S', Mods: port.ModAlt},
		} {
			if !r.w.modalRepeat(rep) {
				t.Fatalf("modalRepeat(%+v) = false, want true", rep)
			}
			r.w.Event(r.h, rep)
		}
		if r.w.keys != keys || r.w.touches != touches || strings.Contains(r.w.Message(), "discarded") {
			t.Fatalf("repeats with varied mods/case changed behind: keys %d->%d touches %d->%d msg %q",
				keys, r.w.keys, touches, r.w.touches, r.w.Message())
		}
		if got := r.w.FileEditor().Doc.Buf.Snapshot().Text().String(); got != beforeText {
			t.Fatalf("swallowed repeats mutated buffer")
		}

		// Uppercase KeyRelease matches samePhysical and clears the hold without counting.
		r.w.Event(r.h, port.KeyRelease{Key: port.KeyRune, Rune: 'S'})
		if r.w.keyDown || r.w.modalHeld {
			t.Fatalf("KeyRelease did not clear hold: keyDown=%v modalHeld=%v", r.w.keyDown, r.w.modalHeld)
		}
		if r.w.keys != keys || r.w.touches != touches {
			t.Fatalf("KeyRelease itself counted: keys %d->%d touches %d->%d", keys, r.w.keys, touches, r.w.touches)
		}

		finish()
		r.settle()
		r.wantAt("b.go", "Helper")
	})

	t.Run("different_key_while_answer_held", func(t *testing.T) {
		r, _ := ptaWalkWaiting(t)
		keys, touches := r.w.keys, r.w.touches
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.CloseModalOpen() || !r.w.modalHeld {
			t.Fatalf("premise: modal=%v modalHeld=%v", r.w.CloseModalOpen(), r.w.modalHeld)
		}
		// A different key while Esc is still down must act, count, and end the hold.
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyDown})
		if r.w.keys != keys+1 || r.w.touches != touches+1 || r.w.rv.code.landAfter != nil || r.w.modalHeld {
			t.Fatalf("different key while answer held: keys %d->%d touches %d->%d waiting=%v modalHeld=%v",
				keys, r.w.keys, touches, r.w.touches, r.w.rv.code.landAfter != nil, r.w.modalHeld)
		}
	})

	t.Run("ime_text_while_answer_held", func(t *testing.T) {
		r, _ := ptaWalkWaiting(t)
		keys, touches := r.w.keys, r.w.touches
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.CloseModalOpen() || !r.w.modalHeld {
			t.Fatalf("premise: modal=%v modalHeld=%v", r.w.CloseModalOpen(), r.w.modalHeld)
		}
		r.w.TextInput().ReplaceText(0, 0, "x")
		if r.w.keys != keys+1 || r.w.touches != touches+1 || r.w.rv.code.landAfter != nil || r.w.modalHeld {
			t.Fatalf("IME text while answer held: keys %d->%d touches %d->%d waiting=%v modalHeld=%v",
				keys, r.w.keys, touches, r.w.touches, r.w.rv.code.landAfter != nil, r.w.modalHeld)
		}
	})

	t.Run("shifted_symbol_same_physical", func(t *testing.T) {
		r := newDefRig(t)
		finish := defPhases[0].start(r)
		// Press cmd-shift-+ before opening a waiting-only modal so heldKey is '+'.
		r.w.Event(r.h, port.Stroke{Key: port.KeyRune, Rune: '+', Mods: port.ModCmd | port.ModShift})
		r.w.OpenCloseModal(r.h, CloseQuit, []*view.Document{r.w.cur.doc}, nil)
		if !r.w.CloseModalOpen() || !r.w.modalHeld {
			t.Fatalf("premise: modal=%v modalHeld=%v", r.w.CloseModalOpen(), r.w.modalHeld)
		}
		// settleModal ends the waiting-only modal on the next frame while '+' is still down.
		r.frame()
		if r.w.CloseModalOpen() || !r.w.modalHeld {
			t.Fatalf("premise after settle: modal=%v modalHeld=%v", r.w.CloseModalOpen(), r.w.modalHeld)
		}
		keys, touches := r.w.keys, r.w.touches
		eq := port.Stroke{Key: port.KeyRune, Rune: '='}
		if !r.w.modalRepeat(eq) {
			t.Fatal("modalRepeat('=') = false when heldKey is '+'")
		}
		r.w.Event(r.h, eq)
		if r.w.keys != keys || r.w.touches != touches {
			t.Fatalf("shifted-symbol repeat '=' counted: keys %d->%d touches %d->%d", keys, r.w.keys, touches, r.w.touches)
		}
		r.w.Event(r.h, port.KeyRelease{Key: port.KeyRune, Rune: '='})
		if r.w.modalHeld || r.w.keyDown {
			t.Fatalf("KeyRelease('=') did not clear hold for '+'")
		}
		r.w.Event(r.h, eq)
		if r.w.keys != keys+1 || r.w.touches != touches+1 {
			t.Fatalf("fresh '=' after release did not count: keys %d->%d touches %d->%d", keys, r.w.keys, touches, r.w.touches)
		}
		finish()
	})

	t.Run("click_answer_then_key_counts", func(t *testing.T) {
		r, _ := ptaWalkWaiting(t)
		// Press an ignored key while modal is up so modalHeld=true, then click Cancel.
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyDown})
		if !r.w.modalHeld || !r.w.keyDown {
			t.Fatalf("premise: modalHeld=%v keyDown=%v", r.w.modalHeld, r.w.keyDown)
		}
		b := r.w.modal.btn[2]
		r.s.click(port.Point{X: (b.Min.X + b.Max.X) / 2, Y: (b.Min.Y + b.Max.Y) / 2}, 1)
		if r.w.CloseModalOpen() || r.w.modalHeld || r.w.keyDown {
			t.Fatalf("click Cancel left hold: modal=%v modalHeld=%v keyDown=%v", r.w.CloseModalOpen(), r.w.modalHeld, r.w.keyDown)
		}
		keys, touches := r.w.keys, r.w.touches
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyDown})
		if r.w.keys != keys+1 || r.w.touches != touches+1 || r.w.rv.code.landAfter != nil {
			t.Fatalf("key after click Cancel did not count: keys %d->%d touches %d->%d waiting=%v",
				keys, r.w.keys, touches, r.w.touches, r.w.rv.code.landAfter != nil)
		}
	})

	t.Run("second_prompt_while_key_held", func(t *testing.T) {
		r, _ := ptaWalkWaiting(t)
		keys, touches := r.w.keys, r.w.touches
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.CloseModalOpen() || !r.w.modalHeld {
			t.Fatalf("premise: modal=%v modalHeld=%v", r.w.CloseModalOpen(), r.w.modalHeld)
		}
		// Reopen prompt before Esc is released.
		r.w.OpenCloseModal(r.s.h, CloseQuit, nil, nil)
		r.s.frame()
		if !r.w.CloseModalOpen() || !r.w.modalHeld {
			t.Fatalf("premise 2: modal=%v modalHeld=%v", r.w.CloseModalOpen(), r.w.modalHeld)
		}
		// Repeat of held Esc must not answer prompt 2 or change behind.
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if !r.w.CloseModalOpen() || r.w.keys != keys || r.w.touches != touches || r.w.rv.code.landAfter == nil {
			t.Fatalf("held Esc repeat answered prompt 2 or changed behind: modal=%v keys %d->%d touches %d->%d waiting=%v",
				r.w.CloseModalOpen(), keys, r.w.keys, touches, r.w.touches, r.w.rv.code.landAfter != nil)
		}
		r.w.Event(r.s.h, port.KeyRelease{Key: port.KeyEscape})
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.CloseModalOpen() {
			t.Fatal("fresh Esc after release did not cancel prompt 2")
		}
	})

	t.Run("focus_loss_clears_modal_held", func(t *testing.T) {
		r, _ := ptaWalkWaiting(t)
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.CloseModalOpen() || !r.w.modalHeld {
			t.Fatalf("premise: modal=%v modalHeld=%v", r.w.CloseModalOpen(), r.w.modalHeld)
		}
		r.w.Event(r.s.h, port.FocusEvent{Focused: false})
		r.w.Event(r.s.h, port.FocusEvent{Focused: true})
		if r.w.modalHeld || r.w.keyDown {
			t.Fatalf("focus loss left hold: modalHeld=%v keyDown=%v", r.w.modalHeld, r.w.keyDown)
		}
		keys, touches := r.w.keys, r.w.touches
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.keys != keys+1 || r.w.touches != touches+1 || r.w.rv.code.landAfter != nil {
			t.Fatalf("Esc after focus loss did not count: keys %d->%d touches %d->%d waiting=%v",
				keys, r.w.keys, touches, r.w.touches, r.w.rv.code.landAfter != nil)
		}
	})

	t.Run("non_modal_enter_held_not_modal_repeat", func(t *testing.T) {
		r := newDefRig(t)
		r.w.Run(r.h, CmdFind)
		r.frame()
		r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
		if r.w.inp != nil || !r.w.enterHeld || r.w.modalHeld {
			t.Fatalf("premise: inp=%v enterHeld=%v modalHeld=%v", r.w.inp != nil, r.w.enterHeld, r.w.modalHeld)
		}
		if r.w.modalRepeat(port.Stroke{Key: port.KeyEscape}) {
			t.Fatal("modalRepeat returned true when modalHeld is false")
		}
	})

	t.Run("git_heard_and_undo_not_tripped_by_modal_repeat", func(t *testing.T) {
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
		ed := r.w.FileEditor()
		ed.TextInput().ReplaceText(0, 0, "unsaved\n")
		r.w.OpenCloseModal(r.s.h, CloseQuit, nil, nil)
		r.s.frame()
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.CloseModalOpen() || !r.w.modalHeld {
			t.Fatalf("premise: modal=%v modalHeld=%v", r.w.CloseModalOpen(), r.w.modalHeld)
		}
		// Install an undo highlight directly while modalHeld is still true.
		if _, err := ed.Exec(r.s.h, "edit.undo", view.Args{}); err != nil {
			t.Fatal(err)
		}
		if !ptaUndoShown(r.w) || r.w.rv.git.pressed {
			t.Fatalf("premise: undo=%v gitPressed=%v", ptaUndoShown(r.w), r.w.rv.git.pressed)
		}
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.rv.git.pressed || !ptaUndoShown(r.w) {
			t.Fatalf("modalRepeat tripped behind: gitPressed=%v undo=%v", r.w.rv.git.pressed, ptaUndoShown(r.w))
		}
		// After release, a real key trips both gitHeard and undo.Act.
		r.w.Event(r.s.h, port.KeyRelease{Key: port.KeyEscape})
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if !r.w.rv.git.pressed || ptaUndoShown(r.w) {
			t.Fatalf("real key after release did not trip gitHeard/undo: gitPressed=%v undo=%v", r.w.rv.git.pressed, ptaUndoShown(r.w))
		}
	})
}

func TestZZRev2PromptTakesAllGuardCloseWhyMatrix(t *testing.T) {
	whys := []struct {
		name string
		why  CloseWhy
	}{
		{"CloseQuit", CloseQuit},
		{"CloseWindow", CloseWindow},
		{"CloseHostClose", CloseHostClose},
		{"CloseHostSleep", CloseHostSleep},
	}
	choices := []struct {
		name     string
		choice   CloseChoice
		wantKept bool
	}{
		{"Cancel", ChooseCancel, true},
		{"SaveAll", ChooseSaveAll, false},
		{"DiscardAll", ChooseDiscardAll, false},
	}
	for _, w := range whys {
		for _, c := range choices {
			t.Run(w.name+"/"+c.name, func(t *testing.T) {
				r := newGitOrderRig(t)
				if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
					t.Fatal(err)
				}
				started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
				t.Cleanup(release)
				r.w.Run(r.s.h, CmdCallNext)
				<-started
				r.w.FileEditor().TextInput().ReplaceText(0, 0, "unsaved\n")
				r.w.OpenCloseModal(r.s.h, w.why, nil, nil)
				r.s.frame()
				if !r.w.CloseModalOpen() || r.w.rv.code.landAfter == nil {
					t.Fatalf("premise: modal=%v waiting=%v", r.w.CloseModalOpen(), r.w.rv.code.landAfter != nil)
				}
				r.w.TestAnswerCloseModal(c.choice)
				r.s.until("modal ended", func() bool { return !r.w.CloseModalOpen() })
				if got := r.w.rv.code.landAfter != nil; got != c.wantKept {
					t.Fatalf("%s/%s: waiting=%v, want %v", w.name, c.name, got, c.wantKept)
				}
				release()
				r.s.until("read settled", func() bool { return !r.w.Busy() && !r.w.codeBuilding() })
				r.frames()
				if c.wantKept {
					if r.w.rv.here == nil || r.w.Message() != ptaLanded {
						t.Fatalf("%s/%s: kept landing did not land: here=%v msg=%q", w.name, c.name, r.w.rv.here != nil, r.w.Message())
					}
				} else {
					if r.w.rv.here != nil || r.w.Message() == ptaLanded {
						t.Fatalf("%s/%s: dropped landing still landed: here=%v msg=%q", w.name, c.name, r.w.rv.here != nil, r.w.Message())
					}
				}
			})
		}
	}

	t.Run("CloseTab_joined_by_CloseQuit_drops_wait", func(t *testing.T) {
		r := newGitOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
		t.Cleanup(release)
		r.w.Run(r.s.h, CmdCallNext)
		<-started
		r.w.FileEditor().TextInput().ReplaceText(0, 0, "unsaved\n")
		if err := r.w.CloseFile(r.s.h, "other.txt"); err != errAsking {
			t.Fatalf("premise: CloseFile = %v", err)
		}
		// Whole-program quit joins the open CloseTab prompt.
		r.w.OpenCloseModal(r.s.h, CloseQuit, nil, nil)
		r.s.frame()
		if !r.w.CloseModalOpen() || r.w.modal.why != CloseQuit {
			t.Fatalf("premise: modal=%v why=%v", r.w.CloseModalOpen(), r.w.modal)
		}
		r.w.TestAnswerCloseModal(ChooseDiscardAll)
		if r.w.rv.code.landAfter != nil {
			t.Fatal("CloseTab joined by CloseQuit left landAfter waiting after Discard all")
		}
		release()
		r.s.until("read settled", func() bool { return !r.w.Busy() })
		r.frames()
		if r.w.rv.here != nil || r.w.Message() == ptaLanded {
			t.Fatalf("step landed after CloseQuit joined CloseTab: here=%v msg=%q", r.w.rv.here != nil, r.w.Message())
		}
	})
}

func TestZZRev2PromptTakesAllGuardCloseTabOtherFileAndFailedSave(t *testing.T) {
	for _, tc := range []struct {
		name   string
		choice CloseChoice
	}{
		{"save_all", ChooseSaveAll},
		{"discard_all", ChooseDiscardAll},
	} {
		t.Run("ready_under_prompt_"+tc.name+"_lands_once_without_input", func(t *testing.T) {
			r := newGitOrderRig(t)
			if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
				t.Fatal(err)
			}
			started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
			t.Cleanup(release)
			r.w.Run(r.s.h, CmdCallNext)
			<-started
			r.w.FileEditor().TextInput().ReplaceText(0, 0, "unsaved\n")
			if err := r.w.CloseFile(r.s.h, "other.txt"); err != errAsking {
				t.Fatalf("premise: CloseFile(other.txt) = %v, want errAsking", err)
			}

			var h revPTACountHost
			var wakes atomic.Int32
			r.w.SetWake(func() { wakes.Add(1) })
			now := time.Now()
			frame := func() {
				now = now.Add(16 * time.Millisecond)
				r.w.Frame(&h, port.FrameInfo{Now: now, Size: r.s.size, Scale: 2}, r.s.c, testShaper{W: 8})
			}
			frame() // install &h as w.host

			// Release the base read while the CloseTab prompt is up so it becomes ready behind it.
			release()
			for end := time.Now().Add(10 * time.Second); r.w.Busy() || r.w.codeBuilding() || r.w.Queued(); {
				if time.Now().After(end) {
					t.Fatal("timed out waiting for base read under CloseTab prompt")
				}
				frame()
				time.Sleep(2 * time.Millisecond)
			}
			frame()
			if r.w.rv.here != nil || r.w.rv.code.landAfter == nil {
				t.Fatalf("premise: landed behind CloseTab prompt: here=%v waiting=%v", r.w.rv.here != nil, r.w.rv.code.landAfter != nil)
			}

			// Wrap landAfter to verify it runs exactly once.
			orig := r.w.rv.code.landAfter
			calls := 0
			r.w.rv.code.landAfter = func(host port.Host) {
				calls++
				orig(host)
			}
			h.invals.Store(0)
			wakes.Store(0)

			r.w.TestAnswerCloseModal(tc.choice)
			// Drive Frame ONLY on explicit Invalidate or wake — zero further user input.
			deadline := time.Now().Add(10 * time.Second)
			for r.w.CloseModalOpen() || h.invals.Load() > 0 || wakes.Load() > 0 {
				if time.Now().After(deadline) {
					t.Fatalf("timed out settling %s: modal=%v", tc.name, r.w.CloseModalOpen())
				}
				if h.invals.Swap(0) > 0 || wakes.Swap(0) > 0 {
					frame()
					continue
				}
				time.Sleep(2 * time.Millisecond)
			}
			if r.w.reviewTab() == nil {
				t.Fatal("premise: closing other.txt closed review tab")
			}
			if calls != 1 || r.w.rv.here == nil || r.w.rv.code.landAfter != nil || r.w.Message() != ptaLanded {
				t.Fatalf("after CloseTab %s: calls=%d here=%v waiting=%v msg=%q",
					tc.name, calls, r.w.rv.here != nil, r.w.rv.code.landAfter != nil, r.w.Message())
			}
		})
	}

	t.Run("failed_save_all_keeps_prompt_and_landing", func(t *testing.T) {
		r := newGitOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
		t.Cleanup(release)
		r.w.Run(r.s.h, CmdCallNext)
		<-started
		ed := r.w.FileEditor()
		ed.TextInput().ReplaceText(0, 0, "unsaved\n")
		if err := os.Remove(filepath.Join(r.root, "other.txt")); err != nil {
			t.Fatal(err)
		}
		ed.Doc.CheckDisk()
		r.s.until("disk conflict", func() bool { return ed.Doc.DiskConflict() })
		if err := r.w.CloseFile(r.s.h, "other.txt"); err != errAsking {
			t.Fatalf("premise: CloseFile(other.txt) = %v, want errAsking", err)
		}
		r.s.frame()
		r.w.TestAnswerCloseModal(ChooseSaveAll)
		r.s.until("save all failed", func() bool { return r.w.modal != nil && !r.w.modal.busy && len(r.w.modal.left) > 0 })
		if !r.w.CloseModalOpen() || r.w.rv.code.landAfter == nil {
			t.Fatalf("failed Save all on CloseTab: modal=%v waiting=%v", r.w.CloseModalOpen(), r.w.rv.code.landAfter != nil)
		}
		r.w.TestAnswerCloseModal(ChooseCancel)
		release()
		r.s.until("step landed", func() bool { return !r.w.Busy() && r.w.rv.code.landAfter == nil })
		r.frames()
		if r.w.rv.here == nil || r.w.Message() != ptaLanded {
			t.Fatalf("after Cancel following failed CloseTab Save all: here=%v msg=%q", r.w.rv.here != nil, r.w.Message())
		}
	})
}

func TestZZRev2PromptTakesAllGuardCloseReviewTabDropsLanding(t *testing.T) {
	setupReviewOnlyDirty := func(t *testing.T) (*orderRig, func()) {
		t.Helper()
		r := newGitOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		// notes.txt is modified and held ONLY by the review tab (no file tab),
		// so making it unsaved causes closing the review tab to open a CloseTab prompt.
		nt := r.w.tabs["notes.txt"]
		if nt == nil {
			t.Fatal("premise: review does not hold notes.txt")
		}
		if r.w.fileTab(nt) != nil {
			t.Fatal("premise: notes.txt has a file tab")
		}
		nt.ed.TextInput().ReplaceText(0, 0, "unsaved in review\n")

		started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
		t.Cleanup(release)
		r.w.Run(r.s.h, CmdCallNext)
		<-started
		if r.w.rv.code.landAfter == nil || r.w.Message() != ptaWait {
			t.Fatalf("premise: waiting=%v msg=%q", r.w.rv.code.landAfter != nil, r.w.Message())
		}

		rv := r.w.reviewTab()
		r.w.closeReview(r.s.h, r.w.whereIs(rv), rv)
		r.s.frame()
		if !r.w.CloseModalOpen() || r.w.modal.why != CloseTab {
			t.Fatalf("premise: closing dirty review did not open CloseTab prompt: open=%v modal=%v", r.w.CloseModalOpen(), r.w.modal)
		}
		return r, release
	}

	for _, tc := range []struct {
		name     string
		choice   CloseChoice
		wantOpen bool
		wantKept bool
	}{
		{"cancel", ChooseCancel, true, true},
		{"save_all", ChooseSaveAll, false, false},
		{"discard_all", ChooseDiscardAll, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, release := setupReviewOnlyDirty(t)
			r.w.TestAnswerCloseModal(tc.choice)
			r.s.until("modal ended", func() bool { return !r.w.CloseModalOpen() })
			if gotOpen := r.w.reviewTab() != nil; gotOpen != tc.wantOpen {
				t.Fatalf("review tab open=%v, want %v", gotOpen, tc.wantOpen)
			}
			if gotKept := r.w.rv.code.landAfter != nil; gotKept != tc.wantKept {
				t.Fatalf("after closing review (%s): waiting=%v, want %v", tc.name, gotKept, tc.wantKept)
			}
			release()
			r.s.until("read settled", func() bool { return !r.w.Busy() && !r.w.codeBuilding() })
			r.frames()
			if tc.wantKept {
				if r.w.rv.here == nil || r.w.Message() != ptaLanded {
					t.Fatalf("review Cancel did not land: here=%v msg=%q", r.w.rv.here != nil, r.w.Message())
				}
			} else {
				if r.w.rv.here != nil || r.w.Message() == ptaLanded {
					t.Fatalf("closed review (%s) still landed: here=%v msg=%q", tc.name, r.w.rv.here != nil, r.w.Message())
				}
			}
		})
	}
}
