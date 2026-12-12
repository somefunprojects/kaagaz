package view

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// zzDC1Rev3Armed opens a reopened tab whose folder came back with a file
// that clashes on line 1 ("MINE one" against "ONE") and arms Overwrite.
func zzDC1Rev3Armed(t *testing.T) (d *Document, dir, p string) {
	t.Helper()
	d, _, dir, p, _ = reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: armed Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}
	return d, dir, p
}

// The person's way out after a reopen clash whose Overwrite failed for a
// plain reason (an I/O error, a full disk): write's default case sets
// SaveIdle (document.go: default), so the clash question is no longer
// shown, while d.reopened, d.diskRead and the armed overQ all stay. The
// person then edits the clash away. reopenClashRetryLocked needs
// askingLocked, so no merge is offered; the look after the save broke on
// the same disk content; the next cmd-S expires the arm
// (saveTicketLocked -> clearOverQLocked drops diskRead) and is refused
// with clashText (no Overwrite, prev.q == 0 so no noOver record), and its
// end runs no look. The tab then asks the clash question about a buffer
// that no longer clashes, with no merge offered (CanMergeDisk false: no
// diskRead, nothing pending) until the file on disk changes. The promise
// "once they edit the clash away, the merge retries" does not hold.
func TestZZDC1Rev3FailedOverwriteThenEditAwayNeverRetries(t *testing.T) {
	d, _, p := zzDC1Rev3Armed(t)

	st := d.Store.(*srStore)
	st.mu.Lock()
	st.onReplace = func(context.Context, string, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error, bool) {
		return filestore.Result{}, errors.New("input/output error"), true
	}
	st.mu.Unlock()
	d.Save(false) // the Overwrite answer
	d.WaitSave()
	st.mu.Lock()
	st.onReplace = nil
	st.mu.Unlock()
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Fatalf("premise: the failed Overwrite wrote nothing: %q", got)
	}

	// The person edits the clash away: line 1 back to what the tab read,
	// their edit moved to line 2 (no line where both changed).
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatalf("undo: %v", err)
	}
	r39Type(t, d, "two", "MINE ")
	can1 := d.CanMergeDisk()
	// and presses cmd-S, as anyone would
	asked, why := reopenSave(d)
	if d.CanMergeDisk() {
		if !d.MergeDisk(Agent) {
			t.Fatal("CanMergeDisk but MergeDisk did not start")
		}
		d.WaitSave()
	}
	if got := r39Text(d); got != "ONE\nMINE two\n" {
		stv, w := d.Status()
		t.Fatalf("after a failed Overwrite the person edited the clash away; no merge retried: CanMergeDisk after edit=%v; cmd-S asked=%v %q; now CanMergeDisk=%v status=(%v, %q) buffer=%q file=%q",
			can1, asked, why, d.CanMergeDisk(), stv, w, got, readFile(t, p))
	}
}

// Overwrite is offered only when it can work: after the Overwrite answer
// was refused because the file cannot be replaced (another hard link),
// write records overQ.noOver and Overwrite is no longer offered. The person
// then types elsewhere, the clash still standing; the rev-based retry
// (reopenClashRetryLocked) re-judges and askReopenClashLocked -> ask()
// raises a new question with a fresh overQ without noOver, so the next
// cmd-S offers Overwrite again for the very file that still cannot be
// replaced (its answer is refused again: no bytes, a loop of offers).
func TestZZDC1Rev3RetryAfterCannotReplaceOffersOverwriteAgain(t *testing.T) {
	d, dir, p := zzDC1Rev3Armed(t)
	if err := os.Link(p, filepath.Join(dir, "hardlink.go")); err != nil {
		t.Fatal(err)
	}
	asked, why := reopenSave(d)
	if !asked || d.ClashOverwriteOffered() || !isCannotReplaceText(d.Path, why) {
		t.Fatalf("premise: cannot-replace refusal: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}

	// The person types elsewhere; line 1 still clashes.
	r39Type(t, d, "two", "ALSO ")
	if d.CanMergeDisk() {
		if !d.MergeDisk(Agent) {
			t.Fatal("CanMergeDisk but MergeDisk did not start")
		}
		d.WaitSave()
	}
	asked, why = reopenSave(d)
	if !asked {
		t.Fatalf("premise: the clash still asks: %q file=%q", why, readFile(t, p))
	}
	if d.ClashOverwriteOffered() {
		t.Fatalf("Overwrite offered again for a file that still cannot be replaced (hard link unchanged): why=%q", why)
	}
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Fatalf("file written: %q", got)
	}
}
