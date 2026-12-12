package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review rv/saveagent-r2: attacks on clean-tab save protection (R39 amendment).

// Q2/Q3 (BIG): a hard-linked file whose clean cmd-S failed with
// ErrNeedsOverwrite keeps OverwriteOffered() set across an agent's delete or
// non-text write; saveTicketLocked skips writesBackLocked when opt.Overwrite
// is set, so OverwriteInPlace on a clean tab recreates the deleted file or
// overwrites the agent's non-text bytes.
func TestZZSaveagent2OverwriteInPlaceCleanTabRecreatesDeleted(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	link := filepath.Join(dir, "f.link")
	fabWrite(t, p, "one\ntwo\n")
	if err := os.Link(p, link); err != nil {
		t.Fatal(err)
	}
	d := fabOpen(t, p, buffer.Options{})
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)

	// Edit + cmd-S on the hard-linked file arms d.overwriteWhy; undo back to clean.
	ed.TextInput().ReplaceText(0, 0, "x")
	if !d.Save(false) {
		t.Fatal("premise: initial save did not start")
	}
	d.WaitSave()
	if !d.OverwriteOffered() {
		t.Fatalf("premise: expected OverwriteOffered after ErrNeedsOverwrite, failure=%q", d.SaveFailure())
	}
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}

	// Agent deletes the file. Tab is still clean.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.DiskConflict() || d.Modified() {
		t.Fatalf("premise: conflict=%v modified=%v", d.DiskConflict(), d.Modified())
	}

	// OverwriteInPlace (still offered in the strip) must not recreate the
	// deleted file from a clean tab.
	d.OverwriteInPlace()
	d.WaitSave()
	if _, err := os.Stat(p); err == nil {
		t.Errorf("OverwriteInPlace on a clean tab recreated the agent-deleted file")
	}
}

// Q2 (BIG): same OverwriteInPlace bypass when the agent replaced the file with
// non-text content.
func TestZZSaveagent2OverwriteInPlaceCleanTabOverwritesNonText(t *testing.T) {
	old := settleCut
	settleCut = 0
	t.Cleanup(func() { settleCut = old })

	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	link := filepath.Join(dir, "f.link")
	fabWrite(t, p, "one\ntwo\n")
	if err := os.Link(p, link); err != nil {
		t.Fatal(err)
	}
	d := fabOpen(t, p, buffer.Options{})
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)

	ed.TextInput().ReplaceText(0, 0, "x")
	if !d.Save(false) {
		t.Fatal("premise: initial save did not start")
	}
	d.WaitSave()
	if !d.OverwriteOffered() {
		t.Fatalf("premise: expected OverwriteOffered, failure=%q", d.SaveFailure())
	}
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}

	bin := "\x00\x01\x02\xff\xfe"
	fabWrite(t, p, bin)
	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()
	if !d.DiskConflict() || d.Modified() {
		t.Fatalf("premise: conflict=%v modified=%v", d.DiskConflict(), d.Modified())
	}

	d.OverwriteInPlace()
	d.WaitSave()
	if got := fabDisk(t, p); got != bin {
		t.Errorf("OverwriteInPlace on a clean tab overwrote agent non-text content: disk %q, want %q", got, bin)
	}
}

// Q1/Q2 (BIG): dirty answer to "deleted" fails (e.g. transient store error on
// Replace + Read), leaving d.answered == d.question and d.state == SaveIdle.
// The person then undoes back to clean and presses cmd-S: writesBackLocked
// misses it because askingLocked() is false, while saveTicketLocked still uses
// d.answered == d.question -> shown = d.disk (Absent: true), recreating the
// agent-deleted file from a clean tab.
func TestZZSaveagent2FailedDirtyAnswerUndoCleanSaveRecreatesDeleted(t *testing.T) {
	d, e, st := revsaveOpen(t)
	if err := os.Remove(d.Path); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if s, _ := d.Status(); s != SaveDiskChanged {
		t.Fatalf("premise: deletion not seen: %v", s)
	}

	// Dirty edit + failed answer leaves d.answered == d.question, state == SaveIdle.
	e.TextInput().ReplaceText(0, 0, "x")
	st.gone = true
	if !d.Save(false) {
		t.Fatal("premise: dirty answer save did not start")
	}
	d.WaitSave()
	if d.SaveFailure() == "" {
		t.Fatal("premise: dirty answer save did not fail")
	}

	// Store recovers while the file is still deleted; person undoes back to clean.
	st.gone = false
	if _, err := e.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}

	// Clean tab's cmd-S must not recreate the deleted file.
	e.saveKey(false)
	d.WaitSave()
	if _, err := os.Stat(d.Path); err == nil {
		t.Errorf("cmd-S on a clean tab recreated the deleted file via stale d.answered")
	}
}

// Q2 (SMALL): a clean tab's SaveTicket(false) queued behind a merge that finds
// non-text content is intercepted by startAskedLocked before saveTicketLocked,
// setting SaveFailure and SaveOwed and settling the ticket with "save again to
// keep your text" instead of notTextNotSaved.
func TestZZSaveagent2QueuedCleanSaveBehindMergeToNonText(t *testing.T) {
	oldCut, oldRead := settleCut, settleRead
	settleCut = 0
	settleRead = 150 * time.Millisecond
	t.Cleanup(func() { settleCut, settleRead = oldCut, oldRead })

	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})

	bin := "\x00\x01\x02\xff\xfe"
	fabWrite(t, p, bin)
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: merge did not start")
	}

	tk, ok := d.SaveTicket(false)
	if !ok {
		t.Fatal("premise: save was not queued behind merge")
	}
	d.WaitSave()

	if got := fabDisk(t, p); got != bin {
		t.Fatalf("disk changed: %q", got)
	}
	o, why := d.Outcome(tk)
	if o != SaveRefused || why != notTextNotSaved {
		t.Errorf("queued clean ticket: got (%v, %q), want (refused, %q)", o, why, notTextNotSaved)
	}
	if d.SaveFailure() != "" || d.SaveOwed() {
		t.Errorf("clean tab after queued refusal: SaveFailure=%q SaveOwed=%v, want empty/false", d.SaveFailure(), d.SaveOwed())
	}
}

type sa2InDoubtStore struct {
	filestore.Local
	unknown bool
}

func (s *sa2InDoubtStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, b []byte, opt filestore.Options) (filestore.Result, error) {
	if s.unknown {
		s.unknown = false
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return s.Local.Replace(ctx, name, expect, h, b, opt)
}

// Q1 (SMALL): a save in doubt whose delayed write lands unseen after the person
// undoes back to the original text leaves the tab KeptInDoubt (unsaved, buffer
// != disk). oursLocked ignores InDoubt and marks the save clean, so cmd-S
// refuses with nothingOfYours and turns the in-doubt write into a ghost
// conflict instead of writing the person's buffer.
func TestZZSaveagent2InDoubtUndoneToCleanSavesOverDelayedLand(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "v1\n")
	st := &sa2InDoubtStore{Local: filestore.Local{Poll: time.Hour}}
	d := sa1Open(t, st, p)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)

	// Edit to v2 and save -> ErrUnknownOutcome (not yet on disk during look).
	ed.TextInput().ReplaceText(0, 3, "v2\n")
	st.unknown = true
	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()
	if !d.InDoubt() {
		t.Fatal("premise: save is not in doubt")
	}

	// Person undoes back to v1; the delayed v2 write now reaches disk unseen.
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if fabText(d) != "v1\n" {
		t.Fatalf("premise: buffer %q, want v1", fabText(d))
	}
	fabWrite(t, p, "v2\n")

	// Person presses cmd-S to save their buffer (v1) and clear InDoubt.
	tk, ok := d.SaveTicket(false)
	if !ok {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()
	o, why := d.Outcome(tk)
	if o != SaveLanded || fabDisk(t, p) != "v1\n" {
		t.Errorf("cmd-S on InDoubt tab undone to v1 did not land v1: outcome=(%v, %q), disk=%q, conflict=%v",
			o, why, fabDisk(t, p), d.DiskConflict())
	}
}
