package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

func setupThreeLineReopen(t *testing.T, theirs string) (d *Document, top, dir, p string, oldBase wbase, oldSeen filestore.Identity) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p = filepath.Join(dir, "a.go")
	writeAside(t, p, "one\ntwo\nthree\n")
	d, _ = slOpen(t, p)
	r39Type(t, d, "one", "MINE ")
	d.mu.Lock()
	oldBase = d.base
	oldSeen = d.seen
	d.mu.Unlock()
	if !oldBase.ok {
		t.Fatal("premise: tab has a base")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, theirs)
	return d, top, dir, p, oldBase, oldSeen
}

// TestReopenMergeMidMergeClashAttacks exercises the mid-merge clash paths:
// clash appearing on attempt 1 (partial or zero edits on retry), clash
// appearing on attempt 2 after a non-clashing retry, undo history left clean
// after abort, and a non-clashing mid-merge edit still merging cleanly.
func TestReopenMergeMidMergeClashAttacks(t *testing.T) {
	t.Run("zero_edits_on_retry_clash_and_clean_undo", func(t *testing.T) {
		// Theirs changes only line 2; mid-merge user edits line 2 so the retry
		// produces len(edits)==0 with a clash. Must abort, ask, and keep undo
		// history free of any agent edit.
		d, _, _, _, oldBase, oldSeen := setupThreeLineReopen(t, "one\nTWO\nthree\n")
		revBefore := d.Buf.Snapshot().Rev()

		var typed atomic.Bool
		mergeBeforeCommit = func(hd *Document) {
			if hd == d && typed.CompareAndSwap(false, true) {
				at := strings.Index(hd.Buf.Snapshot().Text().String(), "two")
				if at >= 0 {
					r3type(hd, at, "USER ")
				}
			}
		}
		t.Cleanup(func() { mergeBeforeCommit = nil })

		reopenLook(t, d, true)
		if !typed.Load() {
			t.Fatal("premise: mergeBeforeCommit did not fire")
		}
		gotText := r39Text(d)
		st, why := d.Status()
		asking := zzAsking(d)
		d.mu.Lock()
		gotBase, gotSeen, gotRev := d.base, d.seen, d.Buf.Snapshot().Rev()
		d.mu.Unlock()

		const wantText = "MINE one\nUSER two\nthree\n"
		if gotText != wantText || !gotSeen.SameContent(oldSeen) || !sameBase(gotBase, oldBase) || !asking || st != SaveDiskChanged || !clashAsked(why) {
			t.Fatalf("zero-edit mid-merge clash committed: text=%q (want %q), seenUnchanged=%v, baseUnchanged=%v, asking=%v, state=%v, why=%q",
				gotText, wantText, gotSeen.SameContent(oldSeen), sameBase(gotBase, oldBase), asking, st, why)
		}
		// Only the user's single edit was added to the buffer log.
		if gotRev != revBefore+1 {
			t.Fatalf("aborted merge advanced buffer rev from %d to %d (want %d)", revBefore, gotRev, revBefore+1)
		}
		// Undo undoes the user's "USER " edit cleanly, with no agent group in between.
		if _, err := d.Hist.Undo(Human); err != nil {
			t.Fatalf("undo after aborted merge: %v", err)
		}
		if afterUndo := r39Text(d); afterUndo != "MINE one\ntwo\nthree\n" {
			t.Fatalf("after undo: got %q, want %q", afterUndo, "MINE one\ntwo\nthree\n")
		}
	})

	t.Run("clash_on_second_attempt_commits_nothing", func(t *testing.T) {
		d, _, _, _, oldBase, oldSeen := setupThreeLineReopen(t, "one\nTWO\nTHREE\n")
		revBefore := d.Buf.Snapshot().Rev()

		var calls atomic.Int32
		mergeBeforeCommit = func(hd *Document) {
			if hd != d {
				return
			}
			switch calls.Add(1) {
			case 1: // non-clashing edit on line 1
				r3type(hd, 0, "A")
			case 2: // clashing edit on line 2
				at := strings.Index(hd.Buf.Snapshot().Text().String(), "two")
				if at >= 0 {
					r3type(hd, at, "USER ")
				}
			}
		}
		t.Cleanup(func() { mergeBeforeCommit = nil })

		reopenLook(t, d, true)
		if calls.Load() != 2 {
			t.Fatalf("premise: mergeBeforeCommit called %d times, want 2", calls.Load())
		}
		const wantText = "AMINE one\nUSER two\nthree\n"
		gotText := r39Text(d)
		st, why := d.Status()
		d.mu.Lock()
		gotBase, gotSeen := d.base, d.seen
		d.mu.Unlock()
		if gotText != wantText || !gotSeen.SameContent(oldSeen) || !sameBase(gotBase, oldBase) || !zzAsking(d) || st != SaveDiskChanged || !clashAsked(why) {
			t.Fatalf("attempt-2 clash committed: text=%q (want %q), seenUnchanged=%v, baseUnchanged=%v, asking=%v, state=%v, why=%q",
				gotText, wantText, gotSeen.SameContent(oldSeen), sameBase(gotBase, oldBase), zzAsking(d), st, why)
		}
		if rev := d.Buf.Snapshot().Rev(); rev != revBefore+2 {
			t.Fatalf("aborted merge left extra revisions: rev=%d, want %d", rev, revBefore+2)
		}
	})

	t.Run("non_clashing_mid_merge_edit_merges_cleanly", func(t *testing.T) {
		d, _, _, p, oldBase, _ := setupThreeLineReopen(t, "one\nTWO\nTHREE\n")

		var typed atomic.Bool
		mergeBeforeCommit = func(hd *Document) {
			if hd == d && typed.CompareAndSwap(false, true) {
				r3type(hd, 0, "EXTRA ")
			}
		}
		t.Cleanup(func() { mergeBeforeCommit = nil })

		reopenLook(t, d, true)
		if !typed.Load() {
			t.Fatal("premise: mergeBeforeCommit did not fire")
		}
		const wantText = "EXTRA MINE one\nTWO\nTHREE\n"
		if got := r39Text(d); got != wantText {
			t.Fatalf("non-clashing mid-merge edit did not merge: got %q, want %q", got, wantText)
		}
		b, re, _ := reopenBase(d)
		if re || sameBase(b, oldBase) || zzAsking(d) {
			st, why := d.Status()
			t.Fatalf("expected clean reopen commit: reopened=%v baseUnchanged=%v asking=%v state=%v why=%q", re, sameBase(b, oldBase), zzAsking(d), st, why)
		}
		if asked, why := reopenSave(d); asked || readFile(t, p) != wantText {
			t.Fatalf("save after non-clashing mid-merge edit: asked=%v %q file=%q", asked, why, readFile(t, p))
		}
	})
}

// TestReopenMergeClashDisappearsAfterEdit checks that when the person edits
// away a previous clash (unarmed or armed), the tab is not stuck asking
// forever, while a still-clashing edit preserves an armed Overwrite.
func TestReopenMergeClashDisappearsAfterEdit(t *testing.T) {
	t.Run("unarmed_clash_undone_merges_cleanly", func(t *testing.T) {
		d, _, _, p, oldBase, _ := setupThreeLineReopen(t, "one\nTWO\nTHREE\n")

		var typed atomic.Bool
		mergeBeforeCommit = func(hd *Document) {
			if hd == d && typed.CompareAndSwap(false, true) {
				at := strings.Index(hd.Buf.Snapshot().Text().String(), "two")
				if at >= 0 {
					r3type(hd, at, "USER ")
				}
			}
		}
		t.Cleanup(func() { mergeBeforeCommit = nil })

		reopenLook(t, d, true)
		if !zzAsking(d) {
			t.Fatal("premise: tab is asking after mid-merge clash")
		}
		// While the buffer has not changed, CanMergeDisk stays false (no spin).
		if d.CanMergeDisk() {
			t.Fatal("CanMergeDisk is true while buffer has not moved since clash")
		}

		// Person undoes "USER " on line 2, removing the clash while keeping
		// "MINE one" on line 1.
		if _, err := d.Hist.Undo(Human); err != nil {
			t.Fatalf("undo: %v", err)
		}
		if !d.CanMergeDisk() {
			t.Fatal("CanMergeDisk is false after person edited away the clash")
		}
		reopenLook(t, d, true)

		const wantText = "MINE one\nTWO\nTHREE\n"
		if got := r39Text(d); got != wantText {
			t.Fatalf("after clash removed: text=%q, want %q", got, wantText)
		}
		b, re, _ := reopenBase(d)
		st, why := d.Status()
		if re || sameBase(b, oldBase) || zzAsking(d) || st != SaveIdle {
			t.Fatalf("tab stuck asking after clash disappeared: reopened=%v baseUnchanged=%v asking=%v state=%v why=%q", re, sameBase(b, oldBase), zzAsking(d), st, why)
		}
		if asked, why := reopenSave(d); asked || readFile(t, p) != wantText {
			t.Fatalf("save after resolved clash: asked=%v %q file=%q", asked, why, readFile(t, p))
		}
	})

	t.Run("armed_clash_resolved_merges_and_clears_ask", func(t *testing.T) {
		d, _, _, p, oldBase := reopenTab(t, "ONE\ntwo\n")
		reopenLook(t, d, true)
		if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
			t.Fatalf("premise: armed Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
		}
		// Undo "MINE " on line 1 (removing the clash with "ONE") and edit line 2
		// (non-clashing).
		if _, err := d.Hist.Undo(Human); err != nil {
			t.Fatalf("undo: %v", err)
		}
		r39Type(t, d, "two", "MINE ")
		if !d.CanMergeDisk() {
			t.Fatal("CanMergeDisk is false after resolving armed clash")
		}
		if !d.MergeDisk(Agent) {
			t.Fatal("MergeDisk did not start after resolving armed clash")
		}
		d.WaitSave()

		const wantText = "ONE\nMINE two\n"
		if got := r39Text(d); got != wantText {
			t.Fatalf("text=%q, want %q", got, wantText)
		}
		b, re, _ := reopenBase(d)
		st, why := d.Status()
		if re || sameBase(b, oldBase) || zzAsking(d) || d.ClashOverwriteOffered() || st != SaveFailed || d.SaveFailure() == "" || !d.SaveOwed() {
			t.Fatalf("after resolving armed clash with unsaved edits: reopened=%v baseUnchanged=%v asking=%v offered=%v state=%v why=%q failure=%q owed=%v",
				re, sameBase(b, oldBase), zzAsking(d), d.ClashOverwriteOffered(), st, why, d.SaveFailure(), d.SaveOwed())
		}
		if asked, why := reopenSave(d); asked || readFile(t, p) != wantText || d.SaveFailure() != "" || d.SaveOwed() {
			t.Fatalf("save after resolving armed clash: asked=%v %q file=%q failure=%q owed=%v", asked, why, readFile(t, p), d.SaveFailure(), d.SaveOwed())
		}
	})

	t.Run("armed_clash_still_clashing_edit_keeps_overwrite_armed_and_stops_retry", func(t *testing.T) {
		d, _, p, _ := reopenClash(t)
		r39Type(t, d, "two", "ALSO ")
		if !d.CanMergeDisk() {
			t.Fatal("premise: CanMergeDisk re-checks after edit")
		}
		if !d.MergeDisk(Agent) {
			t.Fatal("premise: MergeDisk starts to re-check")
		}
		d.WaitSave()
		if d.CanMergeDisk() {
			t.Fatal("CanMergeDisk stayed true after re-confirming clash (would spin)")
		}
		if !d.ClashOverwriteOffered() {
			st, why := d.Status()
			t.Fatalf("still-clashing edit disarmed Overwrite: state=%v why=%q", st, why)
		}
		if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\nALSO two\n" || d.Modified() {
			t.Fatalf("Overwrite after still-clashing edit: asked=%v %q file=%q mod=%v", asked, why, readFile(t, p), d.Modified())
		}
	})
}

// TestReopenMergeSecondReopenDuringFirst exercises a second folder recreation
// happening while the first reopen merge is running.
func TestReopenMergeSecondReopenDuringFirst(t *testing.T) {
	t.Run("second_reopen_non_clashing_during_clashing_first", func(t *testing.T) {
		d, _, dir, p, oldBase, _ := setupThreeLineReopen(t, "one\nTWO\nTHREE\n")

		var fired atomic.Bool
		mergeBeforeCommit = func(hd *Document) {
			if hd == d && fired.CompareAndSwap(false, true) {
				// Make dir1 clash with the buffer AND replace dir1 with dir2
				// holding a non-clashing file ("one\ntwo\nTHREE\n").
				at := strings.Index(hd.Buf.Snapshot().Text().String(), "two")
				if at >= 0 {
					r3type(hd, at, "USER ")
				}
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove dir1: %v", err)
					return
				}
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Errorf("mkdir dir2: %v", err)
					return
				}
				writeAside(t, p, "one\ntwo\nTHREE\n")
			}
		}
		t.Cleanup(func() { mergeBeforeCommit = nil })

		reopenLook(t, d, true)
		if !fired.Load() {
			t.Fatal("premise: hook did not fire")
		}
		const wantText = "MINE one\nUSER two\nTHREE\n"
		if got := r39Text(d); got != wantText {
			t.Fatalf("after second non-clashing reopen: text=%q, want %q", got, wantText)
		}
		b, re, _ := reopenBase(d)
		st, why := d.Status()
		if re || sameBase(b, oldBase) || zzAsking(d) || st != SaveIdle {
			t.Fatalf("second reopen did not settle: reopened=%v baseUnchanged=%v asking=%v state=%v why=%q", re, sameBase(b, oldBase), zzAsking(d), st, why)
		}
		if asked, why := reopenSave(d); asked || readFile(t, p) != wantText {
			t.Fatalf("save into dir2: asked=%v %q file=%q", asked, why, readFile(t, p))
		}
	})

	t.Run("second_reopen_same_bytes_clashing_updates_awayFile_to_dir2", func(t *testing.T) {
		const theirs = "one\nTWO\nTHREE\n"
		d, _, dir, p, oldBase, oldSeen := setupThreeLineReopen(t, theirs)

		var fired atomic.Bool
		mergeBeforeCommit = func(hd *Document) {
			if hd == d && fired.CompareAndSwap(false, true) {
				at := strings.Index(hd.Buf.Snapshot().Text().String(), "two")
				if at >= 0 {
					r3type(hd, at, "USER ")
				}
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove dir1: %v", err)
					return
				}
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Errorf("mkdir dir2: %v", err)
					return
				}
				writeAside(t, p, theirs)
			}
		}
		t.Cleanup(func() { mergeBeforeCommit = nil })

		reopenLook(t, d, true)
		if !fired.Load() {
			t.Fatal("premise: hook did not fire")
		}
		const wantText = "MINE one\nUSER two\nthree\n"
		if got := r39Text(d); got != wantText {
			t.Fatalf("clashing second reopen committed text: %q (want %q)", got, wantText)
		}
		d.mu.Lock()
		gotBase, gotSeen, gotEntry, gotAway := d.base, d.seen, d.entry, d.awayFile
		d.mu.Unlock()
		if !sameBase(gotBase, oldBase) || !gotSeen.SameContent(oldSeen) {
			t.Fatalf("clashing second reopen moved base or seen: baseUnchanged=%v seenUnchanged=%v", sameBase(gotBase, oldBase), gotSeen.SameContent(oldSeen))
		}
		if gotAway.q == 0 || !sameEntry(gotAway.id.Entry, gotEntry) {
			t.Fatalf("awayFile did not record dir2's entry: away=%+v d.entry=%+v", gotAway, gotEntry)
		}
		// Arm and answer Overwrite: writes into dir2 cleanly.
		if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
			t.Fatalf("arm Overwrite for dir2: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
		}
		if asked, why := reopenSave(d); asked || readFile(t, p) != wantText {
			t.Fatalf("Overwrite into dir2: asked=%v %q file=%q", asked, why, readFile(t, p))
		}
	})

	t.Run("direct_merge_aborts_when_d_at_changes_mid_merge", func(t *testing.T) {
		d, _, dir, p, oldBase, oldSeen := setupThreeLineReopen(t, "one\nTWO\nTHREE\n")
		<-zzLook(d)
		d.WaitSave()

		var switched atomic.Bool
		mergeBeforeCommit = func(hd *Document) {
			if hd == d && switched.CompareAndSwap(false, true) {
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove dir1: %v", err)
					return
				}
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Errorf("mkdir dir2: %v", err)
					return
				}
				writeAside(t, p, "ONE\ntwo\nthree\n")
				// Direct d.merge has no inFlight, so CheckDisk reopens dir2 right here.
				hd.CheckDisk()
			}
		}
		t.Cleanup(func() { mergeBeforeCommit = nil })

		d.merge(context.Background(), Agent)
		if !switched.Load() {
			t.Fatal("premise: hook did not fire")
		}
		// Stale dir1 merge must not have committed dir1's "TWO\nTHREE\n" or advanced seen/base.
		if got := r39Text(d); got != "MINE one\ntwo\nthree\n" {
			t.Fatalf("stale dir1 merge modified buffer: %q", got)
		}
		d.mu.Lock()
		gotBase, gotSeen := d.base, d.seen
		d.mu.Unlock()
		if !sameBase(gotBase, oldBase) || !gotSeen.SameContent(oldSeen) {
			t.Fatalf("stale dir1 merge advanced base or seen: baseUnchanged=%v seenUnchanged=%v", sameBase(gotBase, oldBase), gotSeen.SameContent(oldSeen))
		}
		// Now merging dir2 sees dir2's clash on line 1 and asks cleanly.
		if !d.MergeDisk(Agent) {
			t.Fatal("expected dir2 merge to be pending")
		}
		d.WaitSave()
		if got := r39Text(d); got != "MINE one\ntwo\nthree\n" || !zzAsking(d) {
			st, why := d.Status()
			t.Fatalf("dir2 clashing merge: text=%q asking=%v state=%v why=%q", got, zzAsking(d), st, why)
		}
	})
}
