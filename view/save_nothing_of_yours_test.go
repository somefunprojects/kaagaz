package view

import (
	"github.com/somefunprojects/kaagaz/view/filestore"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// The front's ruling amending R39 (1): a save of a tab with nothing unsaved
// never writes over a change on disk not brought in yet; it brings the change
// in (now, or when the wait it is under ends) and says so.

// waitText waits up to 5 s for the buffer to hold want.
func waitText(t *testing.T, d *Document, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		d.WaitSave()
		if fabText(d) == want {
			return
		}
	}
	t.Fatalf("the change on disk was not brought in: buffer %q, want %q", fabText(d), want)
}

// The agent's write lands unseen just before cmd-S: the save meets it at
// the store, writes nothing, and the look after it brings it in.
func TestSaveCleanTabMeetsUnseenAgentWrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})
	agent := "one\ntwo\nthree by the agent\n"
	fabWrite(t, p, agent) // no look: the store's poll is an hour away

	tk, ok := d.SaveTicket(false)
	if !ok {
		t.Fatal("premise: the save did not start")
	}
	d.WaitSave()
	if got := fabDisk(t, p); got != agent {
		t.Fatalf("a save with nothing unsaved wrote over the agent's write: disk %q", got)
	}
	if o, why := d.Outcome(tk); o != SaveRefused || why != nothingOfYours {
		t.Errorf("ticket: %v %q, want refused %q", o, why, nothingOfYours)
	}
	waitText(t, d, agent)
	if d.Modified() || d.SaveOwed() || d.SaveFailure() != "" || d.SavedNote() != "" {
		t.Errorf("after the bring-in: modified %v, owed %v, failure %q, saved note %q", d.Modified(), d.SaveOwed(), d.SaveFailure(), d.SavedNote())
	}
	if n := d.MergeNote(); !strings.Contains(n, "agent changed line 3") {
		t.Errorf("merge note %q", n)
	}
}

// A change that is found and can be merged now: the save starts the merge.
func TestSaveCleanTabBringsPendingChangeIn(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})
	agent := "one\nTWO by the agent\n"
	fabWrite(t, p, agent)
	d.CheckDisk() // found, not brought in (the look alone merges nothing)
	if !d.CanMergeDisk() {
		t.Fatal("premise: no change to bring in")
	}
	if _, ok := d.SaveTicket(false); ok {
		t.Error("a save with nothing unsaved over a pending change was taken")
	}
	d.WaitSave()
	if got := fabDisk(t, p); got != agent {
		t.Fatalf("disk %q, want the agent's %q", got, agent)
	}
	waitText(t, d, agent)
}

// cmd-S during the truncation wait: nothing is written, the strip says so,
// and when the wait ends the agent's text comes in as it is.
func TestSaveCleanTabDuringTruncatedWaitBringsInAtItsEnd(t *testing.T) {
	old := settleCut
	settleCut = 300 * time.Millisecond
	defer func() { settleCut = old }()

	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\n")
	d := fabOpen(t, p, buffer.Options{})
	agent := "one\ntwo" // the agent cut the last line, no final line break
	fabWrite(t, p, agent)
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: the merge did not start")
	}
	d.WaitSave()
	if n := d.MergeNote(); !strings.Contains(n, "truncated") {
		t.Fatalf("premise: not waiting: %q", n)
	}

	ed := NewEditor(d, port.FontSpec{})
	if r := ed.saveKey(false); r != Failed {
		t.Errorf("cmd-S result %v, want Failed", r)
	}
	if note, _ := ed.notes(); !strings.Contains(note, nothingOfYours) {
		t.Errorf("the strip does not say why nothing was saved: %q", note)
	}
	d.WaitSave()
	if got := fabDisk(t, p); got != agent {
		t.Fatalf("disk %q, want the agent's %q", got, agent)
	}
	waitText(t, d, agent)
	if got := fabDisk(t, p); got != agent || d.Modified() {
		t.Errorf("after the wait: disk %q, modified %v", got, d.Modified())
	}
}

// The person's unsaved text still wins every race (R39 (1)), and says so.
func TestSaveDirtyTabDuringTruncatedWaitStillWins(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\n")
	d := fabOpen(t, p, buffer.Options{})
	fabType(t, d, "two", "mine ")
	fabWrite(t, p, "one\ntwo\nthree\nfour by the agent")
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: the merge did not start")
	}
	d.WaitSave()
	if !d.Save(false) {
		t.Fatal("the person's save was not taken")
	}
	d.WaitSave()
	if got, want := fabDisk(t, p), "one\nmine two\nthree\n"; got != want {
		t.Fatalf("disk %q, want the person's %q", got, want)
	}
	if n := d.SavedNote(); n != "overwrote unmerged disk changes" {
		t.Errorf("saved note %q", n)
	}
}

// R39 as amended 2026-12-10: a clean tab under the "deleted" question does
// not offer cmd-S, and its cmd-S refuses saying how to write the text back;
// an edit, then cmd-S, does.
func TestSaveCleanTabUnderDeletedRefusesAndEditThenSaveWrites(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	ed := NewEditor(d, port.FontSpec{})
	ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }
	if note, _ := ed.notes(); strings.Contains(note, "<file.save>") || !strings.Contains(note, "deleted") {
		t.Errorf("the deleted question on a clean tab: %q", note)
	}
	if r := ed.saveKey(false); r != Failed {
		t.Errorf("cmd-S result %v, want Failed", r)
	}
	if note, _ := ed.notes(); !strings.Contains(note, deletedNotSaved) {
		t.Errorf("the strip does not say why: %q", note)
	}
	d.WaitSave()
	if _, err := os.Stat(p); err == nil {
		t.Fatal("recreated")
	}
	if d.SaveOwed() || d.SaveFailure() != "" {
		t.Errorf("owed %v, failure %q", d.SaveOwed(), d.SaveFailure())
	}

	fabType(t, d, "two", "x")
	if note, _ := ed.notes(); !strings.Contains(note, "<file.save> overwrite") {
		t.Errorf("the deleted question on a dirty tab does not offer cmd-S: %q", note)
	}
	if r := ed.saveKey(false); r != Done {
		t.Fatalf("dirty cmd-S result %v", r)
	}
	d.WaitSave()
	if got := fabDisk(t, p); got != "one\nxtwo\n" {
		t.Errorf("disk %q", got)
	}
}

// The same under "replaced with non-text content".
func TestSaveCleanTabUnderNonTextRefuses(t *testing.T) {
	old := settleCut
	settleCut = 0
	defer func() { settleCut = old }()
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})
	bin := "\x00\x01\x02\xff\xfe"
	fabWrite(t, p, bin)
	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()
	if !d.DiskConflict() {
		st, why := d.Status()
		t.Fatalf("premise: not asked: %d %q", st, why)
	}
	ok, why := d.saveSaying(false)
	d.WaitSave()
	if ok || why != notTextNotSaved {
		t.Errorf("cmd-S: %v %q", ok, why)
	}
	if got := fabDisk(t, p); got != bin {
		t.Errorf("disk %q", got)
	}
}

// TestZZRevSaveAFailedSaveOfADeletedFileIsSaid's promise on the tab it
// still applies to (a clean tab's cmd-S under "deleted" refuses, R39 as
// amended): the person's answer on a dirty tab fails and is said.
func TestSaveDirtyTabFailedAnswerToDeletedIsSaid(t *testing.T) {
	d, e, st := revsaveOpen(t)
	e.TextInput().ReplaceText(0, 0, "x")
	if err := os.Remove(d.Path); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if s, _ := d.Status(); s != SaveDiskChanged {
		t.Fatalf("premise: the deletion was not seen: %v", s)
	}
	st.gone = true
	if !d.Save(false) {
		t.Fatal("the save did not start")
	}
	d.WaitSave()
	if why := d.SaveFailure(); why == "" {
		t.Error("the asked save failed and the close path has nothing to say")
	}
	// the original's guard: with the text back to what was last loaded
	// (not Modified), the failure is still said, and no save is offered
	if _, err := e.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return the tab to clean")
	}
	if why := d.SaveFailure(); why == "" {
		t.Error("clean again: the failed save of the only copy is not said")
	}
	if d.CleanRefusal() != deletedNotSaved {
		t.Errorf("clean again: CleanRefusal %q", d.CleanRefusal())
	}
}

// The reopen clash with nothing of the person's (typed, then undone):
// Overwrite is neither offered nor done, the question loses its Overwrite
// words, and cmd-S says to reload. Redone, the text is theirs again:
// Overwrite is offered and writes it.
func TestSaveClashUndoneRefusesRedoneOverwrites(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.ClashOverwriteOffered() {
		t.Error("clean: Overwrite offered")
	}
	if _, why := d.Status(); why != clashText(p) {
		t.Errorf("clean: the question %q, want the one without Overwrite", why)
	}
	if ok, why := d.saveSaying(false); ok || why != clashNotSaved {
		t.Errorf("clean cmd-S: %v %q", ok, why)
	}
	d.WaitSave()
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Fatalf("clean cmd-S wrote: %q", got)
	}
	if _, err := ed.Exec(&nopHost{}, "edit.redo", Args{}); err != nil {
		t.Fatal(err)
	}
	if !d.ClashOverwriteOffered() {
		t.Fatal("redone: Overwrite not offered")
	}
	if !d.Save(false) {
		t.Fatal("redone: the Overwrite answer did not start")
	}
	d.WaitSave()
	if got := readFile(t, p); got != "MINE one\ntwo\n" {
		t.Errorf("redone Overwrite: disk %q", got)
	}
}

// Restated from TestZZSaveclash1QueuedClashNotSavedUndoneDropsOverwriteFromStatus
// (its temp folder's name holds "Overwrite"): a clash question re-asked
// with "; not saved" and undone to clean is the question without its
// Overwrite words, and no strip offers Overwrite.
func TestSaveClashQueuedNotSavedUndoneDropsOverwriteWords(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	d.mu.Lock()
	snap := d.Buf.Snapshot()
	_, ok1 := d.saveTicketLocked(snap, false, filestore.Options{}, false, nil)
	_, ok2 := d.saveTicketLocked(snap, false, filestore.Options{}, false, nil)
	d.mu.Unlock()
	if !ok1 || !ok2 {
		t.Fatalf("premise: saves did not start/queue: %v %v", ok1, ok2)
	}
	d.WaitSave()
	if _, why := d.Status(); why != clashOverwriteText(p)+"; not saved" {
		t.Fatalf("premise: %q", why)
	}

	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.ClashOverwriteOffered() {
		t.Error("clean: Overwrite offered")
	}
	if _, why := d.Status(); why != clashText(p)+"; not saved" {
		t.Errorf("clean: Status %q", why)
	}
	if note, _ := ed.notes(); strings.Contains(note, "Overwrite:") || strings.Contains(note, "<file.save>") {
		t.Errorf("clean: strip %q", note)
	}
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Fatalf("disk %q", got)
	}
}
