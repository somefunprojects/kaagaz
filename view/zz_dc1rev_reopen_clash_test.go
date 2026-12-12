package view

import (
	"context"
	"os"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// BIG: saveidentity.go:837-839 (reopenCommitLocked) clears d.failed and
// d.saveFailed whenever d.failed == d.awayWhy, even when the person's failed
// cmd-S never saved their text and their edits remain unsaved.
//
// When a reopened clash's cmd-S is refused (SaveFailure() != "", SaveOwed() ==
// true) and the disk file reverts to d.seen while the buffer still holds the
// user's unsaved edits, a background look hits lookLanded's SameContent(d.seen)
// branch (document.go:1471) -> reopenCommitLocked, erasing SaveFailure() and
// SaveOwed() and reporting SaveIdle.
func TestZZDC1RevFailedSaveOnReopenClashClearedBySeenLook(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)

	asked, why := reopenSave(d)
	if !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: armed Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}
	if d.SaveFailure() == "" || !d.SaveOwed() {
		t.Fatalf("premise: refused cmd-S must record SaveFailure and SaveOwed: failure=%q owed=%v", d.SaveFailure(), d.SaveOwed())
	}

	// Disk reverts to d.seen while the buffer still holds "MINE one\ntwo\n".
	writeAside(t, p, "one\ntwo\n")
	<-zzLook(d)
	d.WaitSave()

	if !d.Modified() || r39Text(d) != "MINE one\ntwo\n" {
		t.Fatalf("premise: buffer still holds unsaved edits: mod=%v text=%q", d.Modified(), r39Text(d))
	}
	if d.SaveFailure() == "" || !d.SaveOwed() {
		t.Fatalf("reopenCommitLocked erased failed save while buffer is still unsaved: SaveFailure=%q SaveOwed=%v",
			d.SaveFailure(), d.SaveOwed())
	}
	if st, stWhy := d.Status(); st != SaveFailed {
		t.Fatalf("Status after failed save and reverted disk: got %v (%q), want SaveFailed", st, stWhy)
	}
}

// BIG (same root cause at saveidentity.go:837-839): when an armed Overwrite
// clash is edited away while keeping other unsaved edits and MergeDisk merges
// the disk change without saving the buffer, reopenCommitLocked clears
// d.saveFailed (SaveFailure() == "", SaveOwed() == false) even though the
// earlier cmd-S failed and the user's edits are not on disk.
func TestZZDC1RevFailedSaveOnReopenClashClearedByMerge(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)

	if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: armed Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}
	if d.SaveFailure() == "" || !d.SaveOwed() {
		t.Fatalf("premise: refused cmd-S must record SaveFailure and SaveOwed: failure=%q owed=%v", d.SaveFailure(), d.SaveOwed())
	}

	// Edit away the clash on line 1 while keeping unsaved "MINE " on line 2.
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatalf("undo: %v", err)
	}
	r39Type(t, d, "two", "MINE ")
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: MergeDisk should start after editing away clash")
	}
	d.WaitSave()

	if got := r39Text(d); got != "ONE\nMINE two\n" || readFile(t, p) != "ONE\ntwo\n" {
		t.Fatalf("premise: merged buffer=%q disk=%q", got, readFile(t, p))
	}
	if d.SaveFailure() == "" || !d.SaveOwed() {
		t.Fatalf("reopenCommitLocked erased SaveFailure/SaveOwed though cmd-S never wrote buffer: SaveFailure=%q SaveOwed=%v",
			d.SaveFailure(), d.SaveOwed())
	}
}

// SMALL: external.go:221-228 stamps ext.clashRev = d.Buf.Snapshot().Rev() when
// merge reads !id.Exists without judging a clash on that revision. If the user
// edited away the clash and the file is momentarily missing during merge's Read
// and restored with identical content and hints before end()'s look(afterOther),
// lookLanded breaks without setting ext.pending and the tab stays stuck asking.
func TestZZDC1RevTransientMissingFileStampsClashRevAndSticksAsking(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if !zzAsking(d) {
		t.Fatal("premise: tab is asking about reopen clash")
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}

	// User edits away the clash ("one\ntwo\n" vs "ONE\ntwo\n").
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if !d.CanMergeDisk() {
		t.Fatal("premise: CanMergeDisk should be true after editing away clash")
	}

	st := d.Store.(*srStore)
	var transient atomic.Bool
	st.mu.Lock()
	st.onBeforeRd = func(context.Context, string) {
		if d.Busy() && transient.CompareAndSwap(false, true) {
			if err := os.Remove(p); err != nil {
				t.Errorf("remove p: %v", err)
			}
		}
	}
	st.onAfterRd = func(_ context.Context, _ string, _ []byte, id filestore.Identity, _ error) {
		if transient.Load() && !id.Exists {
			writeAside(t, p, "ONE\ntwo\n")
			_ = os.Chtimes(p, fi.ModTime(), fi.ModTime())
		}
	}
	st.mu.Unlock()
	t.Cleanup(func() {
		st.mu.Lock()
		st.onBeforeRd, st.onAfterRd = nil, nil
		st.mu.Unlock()
	})

	if !d.MergeDisk(Agent) {
		t.Fatal("premise: MergeDisk did not start")
	}
	d.WaitSave()

	if !d.CanMergeDisk() && zzAsking(d) {
		_, why := d.Status()
		t.Fatalf("tab stuck asking after clash edited away (clashRev stamped on !id.Exists): CanMergeDisk=%v asking=%v why=%q",
			d.CanMergeDisk(), zzAsking(d), why)
	}
	if d.CanMergeDisk() {
		d.MergeDisk(Agent)
		d.WaitSave()
	}
	if got := r39Text(d); got != "ONE\ntwo\n" || zzAsking(d) {
		_, why := d.Status()
		t.Fatalf("expected clean merge after clash edited away: text=%q asking=%v why=%q", got, zzAsking(d), why)
	}
}

// Pre-existing on editor (not introduced by t3/fix-dc1, verified in attacks):
// if Overwrite is armed and the user edits the buffer to match the reopened
// disk file exactly, a look (CheckDisk) hitting lookLanded's holdsLocked case
// (document.go:1509) updates d.base and clears the status to SaveIdle without
// calling reopenCommitLocked or clearAwayLocked, leaving d.reopened=true and
// d.awayArmed=d.question, so a subsequent folder removal+recreation refuses to
// reopen.
func TestZZDC1RevLookHoldsLockedLeavesReopenedAndArmed(t *testing.T) {
	d, _, dir, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: armed Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}

	// User edits the buffer to match the reopened disk file "ONE\ntwo\n".
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatalf("undo: %v", err)
	}
	snap := d.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 3, Text: "ONE"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew, HeadOnly: true}); err != nil {
		t.Fatal(err)
	}
	if got := r39Text(d); got != "ONE\ntwo\n" {
		t.Fatalf("premise: text=%q", got)
	}

	// CheckDisk (look) runs before MergeDisk.
	<-zzLook(d)
	d.WaitSave()

	if st, why := d.Status(); st != SaveIdle || d.Modified() {
		t.Fatalf("premise: buffer equals disk, expected SaveIdle & clean: st=%v why=%q mod=%v", st, why, d.Modified())
	}

	// Now another branch switch removes dir and recreates it with a new file.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "ONE\nTWO\n")
	reopenLook(t, d, false)
	if got := r39Text(d); got != "ONE\nTWO\n" {
		_, re, _ := reopenBase(d)
		d.mu.Lock()
		armed := d.awayAnswerLocked()
		d.mu.Unlock()
		t.Fatalf("after look holdsLocked, subsequent reopen failed to merge (reopened=%v awayAnswerLocked=%v): text=%q", re, armed, got)
	}
}
