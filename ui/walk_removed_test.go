package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/wire"
)

// newGitOrderRig is newOrderRig with Base: "HEAD" (no session snapshot), so
// Workspace.paintBase uses reviewcomp.BaseText as in a git-backed review.
func newGitOrderRig(t *testing.T) *orderRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, orderBase()); err != nil {
		t.Fatal(err)
	}
	r := &orderRig{root: root}
	o := LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "other.txt", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	r.foldRig = foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}
	r.ctl = NewControl(l.W, wire.NewHub(nil))
	t.Cleanup(func() { r.l.Close() })
	r.s.settle()
	r.change(true)
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()
	return r
}

// blockHighlights returns every non-empty Highlight range on removed RowBlocks
// for items whose OldPath or NewPath equals path, keyed by 1-based base line.
func blockHighlights(w *Workspace, path string) map[int][2]int {
	out := map[int][2]int{}
	snap := w.ReviewComposite()
	if snap == nil {
		return out
	}
	for i := range snap.Len() {
		x := snap.Item(i)
		it := snap.ItemOf(x.ID)
		if it == nil || (it.OldPath != path && it.NewPath != path) || x.Text == nil || x.Text.Doc == nil || x.Text.Window == nil {
			continue
		}
		win, ok := x.Text.Window(x.Text.Doc.Buf.Snapshot())
		if !ok {
			continue
		}
		for _, b := range win.Blocks {
			if !b.Note && b.BaseLine >= 0 && b.Highlight != ([2]int{}) {
				out[b.BaseLine+1] = b.Highlight
			}
		}
	}
	return out
}

// holdBaseRead clears Old.Data on path's FileChange and installs a blocking
// reviewcomp.BaseText so path's tint must read its base off the UI goroutine.
// Calling release unblocks the read with (raw, readErr).
func holdBaseRead(t *testing.T, r *orderRig, path string, raw []byte, readErr error) (started <-chan struct{}, release func()) {
	t.Helper()
	cs := r.w.rv.shown.Ledger.ChangeSet
	found := false
	for i := range cs.Files {
		if cs.Files[i].OldPath == path || cs.Files[i].NewPath == path {
			cs.Files[i].Old.Data = nil
			cs.Files[i].Old.Size = int64(len(raw))
			found = true
			break
		}
	}
	for i := range r.w.rv.shown.Items {
		if fc := r.w.rv.shown.Items[i].FileChange(); fc != nil && (fc.OldPath == path || fc.NewPath == path) {
			fc.Old.Data = nil
			fc.Old.Size = int64(len(raw))
		}
	}
	if !found {
		t.Fatalf("premise: %s not in ChangeSet", path)
	}
	st := make(chan struct{})
	gate := make(chan struct{})
	var once bool
	cs.Base.ID = cs.Base.ID + "-held"
	r.w.rv.paint = &reviewcomp.BaseText{
		Key: cs.Base.ID,
		Read: func(ctx context.Context, p string, _ int64) ([]byte, error) {
			if p == path {
				select {
				case <-st:
				default:
					close(st)
				}
				select {
				case <-gate:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				if readErr != nil {
					return nil, readErr
				}
				return raw, nil
			}
			return nil, errors.New("unexpected base read: " + p)
		},
	}
	r.w.rv.code.doc = nil
	r.w.refreshCode()
	r.s.until("rebuilt with unheld base", func() bool { return !r.w.codeBuilding() })
	r.s.frame()
	r.s.until("base read started", func() bool {
		select {
		case <-st:
			return true
		default:
			return false
		}
	})
	return st, func() {
		if !once {
			once = true
			close(gate)
		}
	}
}

// Test 1: A removed-lines stop in a file whose base read is held waits for the
// base read; after release, the caret is on the anchor line or in the
// highlighted block and the highlight isn't empty. Also verifies order-list
// click, next-key cancellation, and failed base read / anchor fallback.
func TestWalkRemovedHeldBaseRead(t *testing.T) {
	t.Run("alt_f6_waits_then_highlights", func(t *testing.T) {
		r := newGitOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
		defer release()

		r.w.Run(r.s.h, CmdCallNext)
		<-started
		if r.w.rv.code.landAfter == nil {
			t.Fatalf("expected landAfter while base read is held (msg=%q)", r.w.Message())
		}
		if !strings.Contains(r.w.Message(), "loading") {
			t.Fatalf("while waiting on base read, status %q should say loading (never claim unshown lines)", r.w.Message())
		}
		if r.w.rv.here != nil {
			t.Fatalf("unexpected highlight while base read held: %+v", r.w.rv.here)
		}
		// Extra frames while held must keep waiting cleanly.
		r.s.frame()
		if r.w.rv.code.landAfter == nil {
			t.Fatal("landAfter dropped while base read was still held")
		}

		release()
		r.s.until("base read landed and stop landed", func() bool {
			return !r.w.Busy() && r.w.rv.code.landAfter == nil
		})
		r.frames()

		if _, ln := reviewCaretLine(r); ln != 36 {
			t.Fatalf("caret line = %d, want 36 (msg=%q)", ln, r.w.Message())
		}
		hls := blockHighlights(r.w, "notes.txt")
		if got := hls[30]; got != ([2]int{0, 3}) {
			t.Fatalf("block highlights = %v, want base line 30 -> [0 3] (here=%+v, msg=%q)", hls, r.w.rv.here, r.w.Message())
		}
		if r.w.Message() != "1/1 base:notes.txt:30-32" {
			t.Fatalf("final status = %q, want %q", r.w.Message(), "1/1 base:notes.txt:30-32")
		}
	})

	t.Run("order_list_click_waits_then_highlights", func(t *testing.T) {
		r := newGitOrderRig(t)
		if _, err := r.order("Removed block.\nbase:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		r.w.Run(r.s.h, CmdReviewOrder)
		r.frames()
		started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
		defer release()

		orderClick(r, orderRowPoint(t, r, orderStopKey(0), true))
		<-started
		if r.w.rv.code.landAfter == nil || !strings.Contains(r.w.Message(), "loading") {
			t.Fatalf("click while base read held: landAfter=%v msg=%q", r.w.rv.code.landAfter != nil, r.w.Message())
		}

		release()
		r.s.until("order click landed after base read", func() bool {
			return !r.w.Busy() && r.w.rv.code.landAfter == nil
		})
		r.frames()

		if _, ln := reviewCaretLine(r); ln != 36 {
			t.Fatalf("caret line = %d, want 36", ln)
		}
		hls := blockHighlights(r.w, "notes.txt")
		if got := hls[30]; got != ([2]int{0, 3}) {
			t.Fatalf("block highlights = %v, want base line 30 -> [0 3]", hls)
		}
		if r.w.Message() != "1/1 base:notes.txt:30-32 Removed block." {
			t.Fatalf("final status = %q", r.w.Message())
		}
	})

	t.Run("next_key_cancels_wait", func(t *testing.T) {
		r := newGitOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
		defer release()

		r.w.Run(r.s.h, CmdCallNext)
		<-started
		if r.w.rv.code.landAfter == nil {
			t.Fatal("premise: expected landAfter while held")
		}
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyDown})
		if r.w.rv.code.landAfter != nil {
			t.Fatal("next keystroke did not cancel pending diff wait")
		}

		release()
		r.s.until("diff settled", func() bool { return !r.w.Busy() })
		r.frames()
		if r.w.rv.here != nil {
			t.Fatalf("cancelled wait still set highlight after release: %+v", r.w.rv.here)
		}
	})

	t.Run("failed_base_read_ends_wait", func(t *testing.T) {
		r := newGitOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), errors.New("git read failed"))
		defer release()

		r.w.Run(r.s.h, CmdCallNext)
		<-started
		release()
		r.s.until("wait ended after failed base read", func() bool {
			return !r.w.Busy() && r.w.rv.code.landAfter == nil
		})
		r.frames()
		if _, ln := reviewCaretLine(r); ln != 36 {
			t.Fatalf("caret line = %d, want 36 (msg=%q)", ln, r.w.Message())
		}
		// noBase falls back to focus blocks (highlighted) or anchor line; either must match status.
		hls := blockHighlights(r.w, "notes.txt")
		if len(hls) == 0 && !strings.Contains(r.w.Message(), "anchor line") {
			t.Fatalf("no highlight and status does not say anchor line: %q", r.w.Message())
		}
	})

	t.Run("no_overlapping_block_lands_on_anchor_and_says_so", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
			t.Fatal(err)
		}
		// Unsaved edit shifts lines by +2 above the hunk and restores lines 30-32
		// so the live diff has no removed block there and the anchor maps through LiveLine.
		tab := r.w.tabs["notes.txt"]
		if tab == nil {
			t.Fatal("premise: notes.txt tab missing")
		}
		agentInsert(t, tab.doc.Buf, 0, "// shift 1\n// shift 2\n")
		snap := tab.doc.Buf.Snapshot()
		off := snap.Text().LineStart(37) // 0-based line 37 = 1-based line 38 (shifted anchor)
		agentInsert(t, tab.doc.Buf, off, "line 30\nline 31\nline 32\n")
		r.frames()

		p := r.w.rv.agentWalk.places[0]
		comp := r.w.ReviewComposite()
		wantAnchor := 0
		for _, id := range comp.Texts(p.items[0]) {
			if a, _, ok := comp.LiveLine(id, tab.doc.Buf.Snapshot(), p.anchor-1); ok {
				wantAnchor = a + 1
				break
			}
		}
		if wantAnchor < 38 {
			t.Fatalf("premise: shifted anchor = %d, want >= 38", wantAnchor)
		}

		msg, line := r.step(CmdCallNext)
		if line != wantAnchor {
			t.Fatalf("caret landed on line %d, want mapped anchor line %d (msg=%q)", line, wantAnchor, msg)
		}
		if r.w.rv.here != nil {
			t.Fatalf("unexpected highlight when removed rows are gone: %+v", r.w.rv.here)
		}
		if !strings.Contains(msg, fmt.Sprintf("anchor line %d", wantAnchor)) || !strings.Contains(msg, "removed lines not shown") {
			t.Fatalf("status %q must state anchor line %d and that removed lines are not shown", msg, wantAnchor)
		}
	})
}

// Test 2: A file over 128 KB with unsaved edits runs its diff in the
// background; stepping onto a removed-lines stop (either immediately or after
// a frame replaces the item with "loading…") waits for it, then lands on the
// highlighted block.
func TestWalkRemovedBigFileBackgroundDiff(t *testing.T) {
	for _, afterFrame := range []bool{false, true} {
		name := "before_frame"
		if afterFrame {
			name = "after_loading_frame"
		}
		t.Run(name, func(t *testing.T) {
			var oldB, newB strings.Builder
			oldB.WriteString("package big\n\nfunc Big() {\n")
			newB.WriteString("package big\n\nfunc Big() {\n")
			for i := 1; i <= 12000; i++ { // ~180 KB (> 128 KB tintSyncMax)
				if i >= 20 && i <= 22 {
					fmt.Fprintf(&oldB, "\tv%05d := %d // GONE\n", i, i)
					continue
				}
				fmt.Fprintf(&oldB, "\tv%05d := %d\n", i, i)
				fmt.Fprintf(&newB, "\tv%05d := %d\n", i, i)
			}
			oldB.WriteString("}\n")
			newB.WriteString("}\n")

			r := newCustomOrderRig(t,
				map[string]string{"big.go": oldB.String(), "keep.go": "package big\n"},
				"keep.go",
				func(root string) {
					if err := os.WriteFile(filepath.Join(root, "big.go"), []byte(newB.String()), 0o644); err != nil {
						t.Fatal(err)
					}
				},
			)
			if _, err := r.order("base:big.go:23-25\n"); err != nil {
				t.Fatal(err)
			}
			tab := r.w.tabs["big.go"]
			if tab == nil {
				t.Fatal("premise: big.go tab missing")
			}

			// Make > 4 KB (tintEditMax) of unsaved edits well below the removed hunk
			// so the whole-file diff must run off the UI goroutine.
			txt := tab.doc.Buf.Snapshot().Text().String()
			at := strings.Index(txt, "\tv00200 := 200\n")
			if at < 0 {
				t.Fatal("premise: marker line missing")
			}
			edited := txt[:at] + strings.ReplaceAll(txt[at:at+20000], "\tv", "\tu") + txt[at+20000:]
			human(t, tab.doc, 0, len(txt), edited)
			if afterFrame {
				r.s.frame() // patchTinted replaces big.go's excerpt with "loading…"
			}

			r.w.Run(r.s.h, CmdCallNext)
			if r.w.rv.code.landAfter != nil && !strings.Contains(r.w.Message(), "loading") {
				t.Fatalf("status while waiting = %q, want loading", r.w.Message())
			}
			if !afterFrame && r.w.rv.code.landAfter == nil {
				t.Fatalf("expected background diff wait on >128 KB edited file (msg=%q)", r.w.Message())
			}

			r.s.until("background diff landed", func() bool {
				return !r.w.Busy() && r.w.rv.code.landAfter == nil
			})
			r.frames()

			if _, ln := reviewCaretLine(r); ln != 23 {
				t.Fatalf("caret line = %d, want 23 (msg=%q)", ln, r.w.Message())
			}
			hls := blockHighlights(r.w, "big.go")
			if got := hls[23]; got != ([2]int{0, 3}) {
				t.Fatalf("block highlights = %v, want base line 23 -> [0 3] (here=%+v, msg=%q)", hls, r.w.rv.here, r.w.Message())
			}
			if r.w.Message() != "1/1 base:big.go:23-25" {
				t.Fatalf("final status = %q, want %q", r.w.Message(), "1/1 base:big.go:23-25")
			}
		})
	}
}

// Test 3: A stop spanning two separate removed runs (both within one excerpt
// and across excerpts) highlights every overlapping run, excludes unrelated
// removed runs in the same file, and clears all highlights on the next key.
func TestWalkRemovedTwoRunsHighlighted(t *testing.T) {
	var oldB, newB strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&oldB, "line %02d\n", i)
		switch {
		case i == 5 || i == 6: // run 1: base 5-6
		case i == 8 || i == 9: // run 2: base 8-9 (same excerpt as run 1)
		case i >= 25 && i <= 27: // run 3: base 25-27 (separate excerpt)
		case i == 42 || i == 43: // run 4: base 42-43 (outside stop)
		default:
			fmt.Fprintf(&newB, "line %02d\n", i)
		}
	}
	r := newCustomOrderRig(t,
		map[string]string{"two.txt": oldB.String(), "keep.txt": "ok\n"},
		"keep.txt",
		func(root string) {
			if err := os.WriteFile(filepath.Join(root, "two.txt"), []byte(newB.String()), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	)
	if _, err := r.order("base:two.txt:5-9\nbase:two.txt:5-27\nbase:two.txt:6-26\n"); err != nil {
		t.Fatal(err)
	}

	// Stop 1: two separate removed runs inside one excerpt (5-6 and 8-9).
	msg, line := r.step(CmdCallNext)
	if msg != "1/3 base:two.txt:5-6,8-9" || line != 5 {
		t.Fatalf("stop 1: msg=%q line=%d", msg, line)
	}
	hls := blockHighlights(r.w, "two.txt")
	if hls[5] != ([2]int{0, 2}) || hls[8] != ([2]int{0, 2}) || len(hls) != 2 {
		t.Fatalf("stop 1 highlights = %v, want {5:[0 2], 8:[0 2]}", hls)
	}

	// Stop 2: full overlap across three runs (5-6, 8-9, 25-27), excluding 42-43.
	msg, line = r.step(CmdCallNext)
	if msg != "2/3 base:two.txt:5-6,8-9,25-27" || line != 5 {
		t.Fatalf("stop 2: msg=%q line=%d", msg, line)
	}
	hls = blockHighlights(r.w, "two.txt")
	if hls[5] != ([2]int{0, 2}) || hls[8] != ([2]int{0, 2}) || hls[25] != ([2]int{0, 3}) {
		t.Fatalf("stop 2 highlights = %v, want {5:[0 2], 8:[0 2], 25:[0 3]}", hls)
	}
	if _, extra := hls[42]; extra {
		t.Fatalf("unrelated removed run at base line 42 was highlighted: %v", hls)
	}

	// Stop 3: partial overlap across runs (line 6 of run 1, all of run 2, lines 25-26 of run 3).
	msg, _ = r.step(CmdCallNext)
	if msg != "3/3 base:two.txt:6,8-9,25-26" {
		t.Fatalf("stop 3: msg=%q", msg)
	}
	hls = blockHighlights(r.w, "two.txt")
	if hls[5] != ([2]int{1, 2}) || hls[8] != ([2]int{0, 2}) || hls[25] != ([2]int{0, 2}) {
		t.Fatalf("stop 3 partial highlights = %v, want {5:[1 2], 8:[0 2], 25:[0 2]}", hls)
	}

	// Next key clears highlights from every run.
	r.w.Event(r.s.h, port.Stroke{Key: port.KeyDown})
	if hls := blockHighlights(r.w, "two.txt"); len(hls) != 0 {
		t.Fatalf("highlights lingered after keystroke: %v", hls)
	}
}

// Test 4: When landPlace skips a stop and nothing is hidden, the status must
// not say "hidden section"; when a section really is hidden, it says so.
func TestWalkSkippedTrueReason(t *testing.T) {
	t.Run("nothing_hidden_no_hidden_section_text", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("notes.txt:5-6\nnotes.txt:21-26\nbase:old.txt:1-3\n"); err != nil {
			t.Fatal(err)
		}
		// Make stop 2 unshown without hiding any section.
		wk := *r.w.rv.agentWalk
		wk.places = append([]orderPlace(nil), wk.places...)
		wk.places[1].items = nil
		r.w.rv.agentWalk = &wk

		r.step(CmdCallNext)
		msg, _ := r.step(CmdCallNext)
		if strings.Contains(msg, "hidden section") {
			t.Fatalf("status falsely said hidden section when nothing was hidden: %q", msg)
		}
		if !strings.Contains(msg, "1 skipped (not shown)") {
			t.Fatalf("status = %q, want 1 skipped (not shown)", msg)
		}
	})

	t.Run("truly_hidden_section_says_hidden_section", func(t *testing.T) {
		r := newCustomOrderRig(t,
			map[string]string{
				"main.go":      "package p\n\nfunc Main() int { return 1 }\n",
				"main_test.go": "package p\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) {}\n",
			},
			"main.go",
			func(root string) {
				if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package p\n\nfunc Main() int { return 2 }\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "main_test.go"), []byte("package p\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) {\n\t_ = Main()\n}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		)
		if _, err := r.order("main_test.go:6\nmain.go:3\n"); err != nil {
			t.Fatal(err)
		}
		r.w.Run(r.s.h, CmdHideTests)
		r.s.until("tests hidden", func() bool { return !r.w.codeBuilding() && r.w.rv.hide.Has(reviewdoc.SectionTests) })
		r.frames()

		msg, line := r.step(CmdCallNext)
		if line != 3 {
			t.Fatalf("expected main.go:3, got line %d (msg=%q)", line, msg)
		}
		if !strings.Contains(msg, "1 skipped (hidden section)") {
			t.Fatalf("truly hidden stop status = %q, want 1 skipped (hidden section)", msg)
		}
	})
}

// Test 5: A folded (ticked) item still lands on its heading, with no highlight,
// and the status explicitly says it is folded (both alt-F6 and Order list click).
func TestWalkFoldedItemLandsOnHeadingAndSaysFolded(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("notes.txt:21-26\nbase:notes.txt:30-32\n"); err != nil {
		t.Fatal(err)
	}
	// Tick both items via CmdMarkReviewed so they fold as in real use.
	c21 := r.w.rv.agentWalk.places[0].items[0]
	c30 := r.w.rv.agentWalk.places[1].items[0]
	r.step(CmdCallNext)
	r.w.Run(r.s.h, CmdMarkReviewed)
	r.s.until("first item ticked and folded", func() bool { return !r.w.codeBuilding() && r.w.rv.code.fold[c21] })
	r.step(CmdCallNext)
	r.w.Run(r.s.h, CmdMarkReviewed)
	r.s.until("second item ticked and folded", func() bool { return !r.w.codeBuilding() && r.w.rv.code.fold[c30] })
	r.frames()
	r.w.rv.agentAt = "" // restart the walk from the beginning

	// alt-F6 onto folded new-side stop.
	msg, line := r.step(CmdCallNext)
	if line != 0 {
		t.Fatalf("folded new-side stop landed in code line %d, want heading (line 0)", line)
	}
	if hd, ok := r.w.headWithCaret(); !ok || r.w.ReviewComposite().ItemOf(hd).Content != c21 {
		t.Fatalf("caret not on folded item's heading (ok=%v)", ok)
	}
	if r.w.rv.here != nil {
		t.Fatalf("folded stop should not highlight: %+v", r.w.rv.here)
	}
	if !strings.Contains(msg, "folded") {
		t.Fatalf("folded new-side stop status = %q, want folded", msg)
	}

	// alt-F6 onto folded removed-lines stop.
	msg, line = r.step(CmdCallNext)
	if line != 0 {
		t.Fatalf("folded base stop landed in code line %d, want heading (line 0)", line)
	}
	if hd, ok := r.w.headWithCaret(); !ok || r.w.ReviewComposite().ItemOf(hd).Content != c30 {
		t.Fatalf("caret not on folded base item's heading (ok=%v)", ok)
	}
	if r.w.rv.here != nil {
		t.Fatalf("folded base stop should not highlight: %+v", r.w.rv.here)
	}
	if !strings.Contains(msg, "folded") {
		t.Fatalf("folded base stop status = %q, want folded", msg)
	}

	// Order list click onto folded removed-lines stop.
	r.w.Run(r.s.h, CmdReviewOrder)
	r.frames()
	orderClick(r, orderRowPoint(t, r, orderStopKey(1), true))
	if hd, ok := r.w.headWithCaret(); !ok || r.w.ReviewComposite().ItemOf(hd).Content != c30 {
		t.Fatalf("order click did not land on folded item's heading (ok=%v)", ok)
	}
	if !strings.Contains(r.w.Message(), "folded") {
		t.Fatalf("order click on folded stop status = %q, want folded", r.w.Message())
	}
}

// Test 6: A pointer press during an older landLater wait (opening a folded file)
// cancels the wait and clears any "loading…" status so the late build does not
// yank the caret back.
func TestWalkClickCancelsFoldedFileLandLater(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("notes.txt:21-26\nbase:notes.txt:30-32\n"); err != nil {
		t.Fatal(err)
	}
	// Fold notes.txt by file and force a multi-frame build so landLater stays queued.
	if r.w.rv.code.foldFiles == nil {
		r.w.rv.code.foldFiles = map[string]bool{}
	}
	r.w.rv.code.foldFiles["notes.txt"] = true
	r.w.rv.code.doc = nil
	r.w.refreshCode()
	r.s.until("notes.txt folded", func() bool { return !r.w.codeBuilding() && r.w.fileFoldedNow("notes.txt") })
	r.frames()

	savedStep := codeStep
	codeStep = 16
	defer func() { codeStep = savedStep }()

	r.w.Run(r.s.h, CmdCallNext)
	if r.w.rv.code.landAfter == nil || !strings.Contains(r.w.Message(), "loading") {
		t.Fatalf("premise: expected folded-file landLater wait with loading status, landAfter=%v msg=%q", r.w.rv.code.landAfter != nil, r.w.Message())
	}
	fr := r.w.fileRect()
	r.s.click(port.Point{X: fr.Min.X + fr.Dx()/2, Y: fr.Min.Y + 20}, 1)
	if r.w.rv.code.landAfter != nil {
		t.Fatal("pointer press did not cancel folded-file landLater wait")
	}
	if strings.Contains(r.w.Message(), "loading") {
		t.Fatalf("pointer press left stale loading status: %q", r.w.Message())
	}
	codeStep = savedStep
	r.s.until("build settled", func() bool { return !r.w.codeBuilding() })
	r.frames()
	if r.w.rv.here != nil {
		t.Fatalf("cancelled folded-file wait still landed highlight: %+v", r.w.rv.here)
	}
}

// Test 7 (manager ruling, walk round 5): unsaved edits touching a new-side
// stop's range land on the mapped anchor line with no tint and say so.
func TestWalkRemovedUnsavedEditsInNewStopLandsOnAnchor(t *testing.T) {
	now := wrLines(80, nil, nil)
	now = strings.Replace(now, "line 5\n", "changed 5\n", 1)
	now = strings.Replace(now, "line 70\n", "changed 70\n", 1)
	r := wrRig(t, wrLines(80, nil, nil), now)
	r.s.until("f.txt loaded", func() bool { return r.w.tabs["f.txt"] != nil })
	tab := r.w.tabs["f.txt"]
	agentInsert(t, tab.doc.Buf, tab.doc.Buf.Snapshot().Text().LineStart(6), strings.Repeat("unsaved\n", 10))
	r.frames()
	if _, err := r.order("f.txt:5-70\n"); err != nil {
		t.Fatal(err)
	}
	msg, line := r.step(CmdCallNext)
	if line != 5 {
		t.Fatalf("caret landed on line %d, want anchor line 5 (msg=%q)", line, msg)
	}
	if r.w.rv.here != nil {
		t.Fatalf("expected no find tint when unsaved edits touch stop range, got here=%+v", r.w.rv.here)
	}
	if !strings.Contains(msg, "at anchor line 5 (unsaved edits)") {
		t.Fatalf("status %q must state anchor line 5 (unsaved edits)", msg)
	}
}
