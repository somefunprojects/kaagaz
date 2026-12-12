package view

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// SMALL: external.go:268-278 (merge's id.SameContent(seen) early return) clears
// d.diskRead and d.state without calling reopenCommitLocked or clearAwayLocked.
// When d.end() invokes d.merge via reopenClashRetryLocked (document.go:1239)
// after d.look(afterOther) has already run, no subsequent look runs. If the
// disk file reverted to d.seen before that merge, d.reopened stays true,
// d.base stays on the deleted folder, d.awayArmed stays set, CanMergeDisk
// becomes false, and the next cmd-S is refused with clashText (no Overwrite)
// even though disk holds d.seen with no clash.
func TestZZDC1Rev2EndMergeSameContentSeenLeavesReopenedStuck(t *testing.T) {
	d, _, _, p, oldBase := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: armed Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}

	// Edit line 2 to trigger reopenClashRetryLocked and start MergeDisk.
	r39Type(t, d, "two", "ALSO ")
	if !d.CanMergeDisk() {
		t.Fatal("premise: CanMergeDisk should be true after edit")
	}

	st := d.Store.(*srStore)
	var reads atomic.Int32
	st.mu.Lock()
	// Read #1: merge's initial Read (still "ONE\ntwo\n", clash updates awayFile.rev).
	// Read #2: look(afterOther)'s Read inside inflight; after it reads "ONE\ntwo\n",
	// edit buffer again (so end()'s reopenClashRetryLocked fires) and revert disk
	// to d.seen ("one\ntwo\n") before end() calls d.merge.
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
		if reads.Add(1) == 2 {
			r39Type(t, d, "two", "MORE ")
			writeAside(t, p, "one\ntwo\n")
		}
	}
	st.mu.Unlock()
	t.Cleanup(func() {
		st.mu.Lock()
		st.onAfterRd = nil
		st.mu.Unlock()
	})

	if !d.MergeDisk(Agent) {
		t.Fatal("premise: MergeDisk did not start")
	}
	d.WaitSave()

	if reads.Load() < 3 {
		t.Fatalf("premise: expected end()'s merge to read reverted disk (reads=%d)", reads.Load())
	}

	b, re, _ := reopenBase(d)
	if re || sameBase(b, oldBase) {
		t.Fatalf("end()->merge(SameContent(seen)) left reopened=%v baseUnchanged=%v", re, sameBase(b, oldBase))
	}
	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\nALSO MORE two\n" {
		t.Fatalf("cmd-S after disk reverted to seen: asked=%v why=%q file=%q", asked, why, readFile(t, p))
	}
}

// SMALL: Reload clears overQ (d.awayFile = overQ{}) in reloadRead
// (saveidentity.go:232) before Store.Read or Buf.Apply. If Reload fails (here
// a transient read error; equally after 8 concurrent edits), look(afterOther)
// hits lookLanded's identical-disk break (document.go:1541) without restoring
// overQ or setting ext.pending. Leaving overQ.q == 0 while d.diskRead == true
// permanently blocks reopenClashRetryLocked and Overwrite even after the user
// edits away the clash.
func TestZZDC1Rev2ReloadFailureClearsOverQAndBlocksClashRetry(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if !zzAsking(d) {
		t.Fatal("premise: tab is asking about reopen clash")
	}

	st := d.Store.(*srStore)
	var failOnce atomic.Bool
	// Make Reload's first read fail transiently with chmod 0000, then restore 0644 onAfterRd.
	if os.Geteuid() == 0 {
		t.Skip("root ignores chmod 0000")
	}
	if err := os.Chmod(p, 0o000); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.onAfterRd = func(_ context.Context, _ string, _ []byte, _ filestore.Identity, err error) {
		if err != nil && failOnce.CompareAndSwap(false, true) {
			_ = os.Chmod(p, 0o644)
		}
	}
	st.mu.Unlock()
	t.Cleanup(func() {
		_ = os.Chmod(p, 0o644)
		st.mu.Lock()
		st.onAfterRd = nil
		st.mu.Unlock()
	})

	if !d.Reload() {
		t.Fatal("premise: Reload did not start")
	}
	d.WaitSave()
	if !failOnce.Load() {
		t.Fatal("premise: Reload read did not hit transient permission error")
	}

	// User edits away the clash on line 1 while keeping "MINE " on line 2.
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatalf("undo: %v", err)
	}
	r39Type(t, d, "two", "MINE ")

	if !d.CanMergeDisk() {
		_, why := d.Status()
		t.Fatalf("after failed Reload and editing away clash, CanMergeDisk=false (overQ.q zeroed): status=%q", why)
	}
}

// SMALL: Discard calls clearAwayAllLocked (closestate.go:142), zeroing
// d.awayFile (overQ) and setting d.state = SaveIdle while leaving d.diskRead
// true and d.reopened true. If the user undoes/edits before ReloadSince
// commits (cancelling the discard, as ReloadSince supports), look(afterOther)
// breaks at document.go:1541, leaving the tab SaveIdle, DiskConflict=false,
// CanMergeDisk=false, and refusing cmd-S with clashText.
func TestZZDC1Rev2DiscardAbortedByTypingClearsOverQAndSticksTab(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: armed Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}

	st := d.Store.(*srStore)
	hook, held, release := srHoldOnce()
	st.mu.Lock()
	st.onBeforeRd = func(context.Context, string) { hook() }
	st.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		st.mu.Lock()
		st.onBeforeRd = nil
		st.mu.Unlock()
	})

	d.Discard()
	s3fWait(t, held, "FlightDiscard read")

	// User undoes "MINE " while FlightDiscard is reading, cancelling the discard
	// and removing the clash with "ONE\ntwo\n".
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatalf("undo: %v", err)
	}
	close(release)
	d.WaitSave()

	if got := r39Text(d); got != "one\ntwo\n" {
		t.Fatalf("premise: discard should have aborted on human undo, got %q", got)
	}
	if !d.CanMergeDisk() {
		stVal, why := d.Status()
		t.Fatalf("aborted Discard left tab unable to merge resolved clash: CanMergeDisk=false Status=(%v, %q) DiskConflict=%v file=%q",
			stVal, why, d.DiskConflict(), readFile(t, p))
	}
}

// SMALL: When Overwrite fails with ErrNeedsOverwrite (e.g. a hard link was
// added to the reopened file), write sets noArm=true and clears d.awayFile to
// overQ{} (document.go:1050,1076) while leaving d.diskRead=true. If the user
// then edits away the clash in the buffer (so merging needs no file replace),
// overQ.q==0 blocks reopenClashRetryLocked and lookLanded breaks at 1541,
// leaving the tab stuck on cannotReplaceText.
func TestZZDC1Rev2CannotReplaceClearsOverQAndBlocksClashRetry(t *testing.T) {
	d, _, dir, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: armed Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}

	// Add a hard link so Local.Replace refuses atomic replace with ErrNeedsOverwrite.
	if err := os.Link(p, filepath.Join(dir, "hardlink.go")); err != nil {
		t.Fatal(err)
	}
	asked, why := reopenSave(d)
	if !asked || d.ClashOverwriteOffered() || !isCannotReplaceText(d.Path, why) {
		t.Fatalf("premise: expected cannotReplaceText refusal: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}

	// User edits away the clash in the buffer.
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if !d.CanMergeDisk() {
		_, stWhy := d.Status()
		t.Fatalf("after cannotReplaceText and editing away clash, CanMergeDisk=false (overQ.q zeroed): status=%q", stWhy)
	}
}
