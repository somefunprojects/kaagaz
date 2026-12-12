// not run when written: an independent reviewer wrote it without a Go toolchain; a manager runs it.

package ui

// Second review of R103 Stage 0 part 3b, replacement test (b), the front's
// ruling: the mark's frame on a review of 150 files and of 1200, the
// review focused (the keys the review pane's, the caret in the item's
// text), counts the file system calls made on the frame thread (the
// mark's event and its frame, diskguard's UI marks) instead of
// allocations: zero at both sizes (promise 6, R61, R102). The look at the
// tree the mark starts is made to touch the disk (an Lstat of the root),
// so a look run inside the event or the frame is a hit; and the look must
// run (a mark that starts no look proves nothing). Each way of marking: the
// key (sent as a stroke through Event, as a host sends it) and a press on
// the mark control.

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

func TestZZRev2MarkFrameNoDiskFocused(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("the disk guard is not armed (KAAGAZ_BIGREPO without KAAGAZ_BIGREPO_GUARD=1)")
	}
	for _, how := range []string{"key", "press"} {
		hits := map[int]int{}
		for _, n := range []int{150, 1200} {
			g, sc := inplaceRig(t, n)
			for i := 0; i < 2000 && g.w.rv.looking; i++ { // a look of the load's: at rest first
				time.Sleep(time.Millisecond)
				g.frame()
			}
			if g.w.rv.looking {
				t.Fatalf("%s, %d files: premise: no look under way before the mark", how, n)
			}
			looked := make(chan struct{}, 64)
			g.w.cfg.ReviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
				_, _ = diskguard.Lstat(sc.root) // a hit if this runs inside the event or the frame
				looked <- struct{}{}
				return "", nil
			}
			k := n / 2
			if err := g.w.CodeReveal(k); err != nil {
				t.Fatal(err)
			}
			g.rest()
			// the review focused: the caret in item k's text, the keys the review pane's
			hd := g.w.codeHeads()[k-1]
			c := g.w.ReviewComposite().ItemOf(hd).Content
			ids := g.w.ReviewComposite().Texts(c)
			if len(ids) == 0 {
				t.Fatalf("%s, %d files: premise: item %d shows text", how, n, k)
			}
			g.w.ReviewList().FocusItem(paneHost{g.h}, ids[0])
			g.w.setFocus(g.h, paneRight)
			g.frame()
			g.rest()
			if g.w.target() != paneRight || g.w.focusedList() != g.w.ReviewList() {
				t.Fatalf("%s, %d files: premise: the review is focused", how, n)
			}
			for _, h := range diskguard.Take() { // before the mark: not the mark's, failures all the same
				if !h.Allowed {
					t.Errorf("%s, %d files: a file system call on the frame thread before the mark: %s %s inside %s", how, n, h.Op, h.Path, h.In)
				}
			}
			s0 := g.w.ReviewComposite()
			switch how {
			case "key":
				keys := g.w.keymap().Keys(CmdMarkReviewed)
				if len(keys) == 0 {
					t.Fatal("premise: a key for the mark")
				}
				g.w.Event(g.h, keys[0]) // the mark's event
			case "press":
				p, ok := g.w.CodeMarkPoint(k)
				if !ok {
					t.Fatalf("%s, %d files: item %d's mark control was not painted", how, n, k)
				}
				g.w.Event(g.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Button: port.ButtonPrimary, Clicks: 1})
				g.w.Event(g.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary})
			}
			g.frame() // the mark's frame
			got := diskguard.Take()
			select {
			case <-looked:
			case <-time.After(60 * time.Second):
				t.Fatalf("%s, %d files: the mark started no look at the tree (R61)", how, n)
			}
			if markOf(t, g.w, g.w.ReviewComposite(), k) == markOf(t, g.w, s0, k) {
				t.Fatalf("%s, %d files: premise: the mark was made (%q)", how, n, g.w.Message())
			}
			hits[n] = len(got)
			for _, h := range got {
				t.Errorf("%s, %d files, the review focused: the mark's event or frame made a file system call on the frame thread: %s %s inside %s (allowed %v)\n%s", how, n, h.Op, h.Path, h.In, h.Allowed, h.Stack)
			}
			// and the frames that take the look's answer in
			for i := 0; i < 4; i++ {
				g.frame()
			}
			for _, h := range diskguard.Take() {
				t.Errorf("%s, %d files: a frame after the mark (the look's answer taken in) made a file system call: %s %s inside %s\n%s", how, n, h.Op, h.Path, h.In, h.Stack)
			}
		}
		t.Logf("%s: file system calls on the frame thread in the mark's event and frame: %d at 150 files, %d at 1200", how, hits[150], hits[1200])
	}
}
