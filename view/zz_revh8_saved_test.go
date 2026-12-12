package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Review of h8 (a save in doubt is saved at its own revision): the other
// places that set the file's text (seen) must move the saved revision with
// it, or keep the file's text (ext.base) when no revision holds it.

// revh8Type inserts s at the end, as one keystroke group of the person's.
func revh8Type(t *testing.T, x *harness, s string) {
	t.Helper()
	cur := x.doc.Buf.Snapshot()
	n := cur.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: s})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := x.doc.Buf.Apply(buffer.Tx{Actor: Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("type %q: %v %+v", s, err, res)
	}
}

// Reload commits the file's text, then records it as the file's. A
// keystroke that lands between the two (the reload runs on its own
// goroutine; the person keeps typing) makes markSavedIfSame miss, and
// Reload then moves seen to the file but leaves savedRev at the text from
// before the reload, with no kept file text (merge keeps ext.base in the
// same case). SMALL here: undoing the keystroke gives the file's text,
// yet it reads as modified. BIG in TestZZRevH8ReloadRaceThenCloseAsks.
func TestZZRevH8ReloadRaceUndoToFileText(t *testing.T) {
	x, _, p := h8Open(t)
	writeFile(t, p, "agent\n", 0o644) // the person will load it (cmd-alt-R)

	x.doc.diskMu.Lock() // fromDisk: after the reload's commit, before it is recorded
	locked := true
	defer func() {
		if locked {
			x.doc.diskMu.Unlock()
		}
	}()
	if !x.doc.Reload() {
		t.Fatal("reload did not start")
	}
	for deadline := time.Now().Add(10 * time.Second); x.doc.Buf.Snapshot().Text().String() != "agent\n"; {
		if time.Now().After(deadline) {
			t.Fatalf("reload never committed: %q", x.doc.Buf.Snapshot().Text().String())
		}
		time.Sleep(time.Millisecond)
	}
	revh8Type(t, x, "x") // the keystroke in that moment
	x.doc.diskMu.Unlock()
	locked = false
	x.doc.WaitSave()

	h8Check(t, x, p, "keystroke after the reload", false)
	h8Undo(t, x)
	h8Check(t, x, p, "keystroke undone: the file's text", true)
}

// The same race; undoing the keystroke and then the reload brings back the
// old saved text: Modified compares with savedRev's text and says clean,
// and a close asks nothing, while the file holds the reloaded text.
func TestZZRevH8ReloadRaceThenCloseAsks(t *testing.T) {
	x, _, p := h8Open(t)
	writeFile(t, p, "agent\n", 0o644)
	x.doc.diskMu.Lock()
	if !x.doc.Reload() {
		x.doc.diskMu.Unlock()
		t.Fatal("reload did not start")
	}
	for deadline := time.Now().Add(10 * time.Second); x.doc.Buf.Snapshot().Text().String() != "agent\n"; {
		if time.Now().After(deadline) {
			x.doc.diskMu.Unlock()
			t.Fatal("reload never committed")
		}
		time.Sleep(time.Millisecond)
	}
	revh8Type(t, x, "x")
	x.doc.diskMu.Unlock()
	x.doc.WaitSave()
	h8Undo(t, x)
	h8Undo(t, x) // back to "v0\n"; the file holds "agent\n"
	if x.doc.Buf.Snapshot().Text().String() != "v0\n" || readFile(t, p) != "agent\n" {
		t.Fatalf("setup: buffer %q disk %q", x.doc.Buf.Snapshot().Text().String(), readFile(t, p))
	}
	if !x.doc.Unwritten() {
		t.Fatal("a close would ask nothing and lose \"v0\\n\": the file holds \"agent\\n\"")
	}
	if x.doc.Modified() {
		return
	}
	t.Fatal("Modified is false for \"v0\\n\" over a file holding \"agent\\n\"")
}

// Two saves in doubt (A then B); the person undoes to A's text; A is read
// back. B is still in doubt (a host store may land it later, out of
// order), yet markSavedIfSame, called by the landed branch, clears the
// save failure: Unwritten turns false and a close asks nothing. With one
// save in doubt, lost, and the same undo, the failure stays and the close
// asks (TestZZRevH8OneDoubtUndoKeepsAsking): a later doubt must not be
// dropped by an earlier one's confirmation.
func TestZZRevH8LaterDoubtSurvivesEarlierConfirmation(t *testing.T) {
	x, s, p := h8Open(t, "defer", "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Set(t, x, "v2\n")
	h8Save(x)
	h8Undo(t, x) // "v1\n", A's text
	s.land(t, 0)
	x.doc.CheckDisk()
	h8Check(t, x, p, "A read back", true)
	if !x.doc.Unwritten() || x.doc.SaveFailure() == "" {
		t.Fatalf("B (\"v2\\n\") is still in doubt, yet Unwritten=%v SaveFailure=%q: a close now asks nothing and B may land after it",
			x.doc.Unwritten(), x.doc.SaveFailure())
	}
}

// Held: one save in doubt, lost; undo to the file's text: the close asks.
func TestZZRevH8OneDoubtUndoKeepsAsking(t *testing.T) {
	x, _, p := h8Open(t, "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Undo(t, x)
	x.doc.CheckDisk()
	h8Check(t, x, p, "undo to the file's text", true)
	if !x.doc.Unwritten() {
		t.Fatal("a save in doubt is still owed, yet Unwritten is false")
	}
}

// Held: a save in doubt, then a reload (inDoubt is not cleared by it),
// then the old save lands late: not clean, not "saved", close asks; undoing
// the reload gives the landed text, clean.
func TestZZRevH8ReloadThenOldDoubtLands(t *testing.T) {
	x, s, p := h8Open(t, "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	writeFile(t, p, "agent\n", 0o644)
	x.doc.CheckDisk() // asked about: a save's outcome is unknown
	x.doc.Reload()
	x.doc.WaitSave()
	h8Check(t, x, p, "reloaded", true)
	s.land(t, 0)
	x.doc.CheckDisk()
	// R106 (6), front ruling 2026-11-26: the reload retired the save in
	// doubt; its landing is an outside change, never "saved": taken up (a
	// host's merge pass, as each frame makes), it is asked about
	if x.doc.MergeDisk(Agent) {
		x.doc.WaitSave()
	}
	if st, _ := x.doc.Status(); st == SaveSaved || !x.doc.DiskConflict() {
		t.Fatalf("old save lands after the reload: status %v, DiskConflict %v (want asked, never saved)", st, x.doc.DiskConflict())
	}
	h8Check(t, x, p, "old save lands after the reload")
	h8Undo(t, x)
	h8Check(t, x, p, "reload undone: the landed text", true)
	h8Redo(t, x)
	h8Check(t, x, p, "redo the reload")
}

// Held: a save in doubt that lands, then an agent's buffer edit, then the
// person's undo of their own typing: the agent's text is not on disk.
func TestZZRevH8DoubtLandsThenAgentEditThenUndo(t *testing.T) {
	x, s, p := h8Open(t, "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	cur := x.doc.Buf.Snapshot()
	cs, _ := change.New(cur.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// agent\n"})
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	revh8Type(t, x, "y")
	s.land(t, 0)
	x.doc.CheckDisk()
	h8Check(t, x, p, "landed under an agent edit and typing", false)
	h8Undo(t, x)
	h8Check(t, x, p, "person's typing undone; agent's line stays", false)
}

// Held: a save of the same bytes twice, in doubt, the second at a later
// revision reached by undo then redo; the landing picks the newest.
func TestZZRevH8IdenticalBytesTwice(t *testing.T) {
	x, s, p := h8Open(t, "defer", "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Undo(t, x)
	h8Redo(t, x) // "v1\n" again, a later revision
	h8Save(x)
	s.land(t, 1)
	x.doc.CheckDisk()
	h8Check(t, x, p, "second identical save lands", true)
	h8Undo(t, x)
	h8Check(t, x, p, "undo before both", false)
	s.land(t, 0) // the first lands late: same bytes, nothing moves
	x.doc.CheckDisk()
	h8Check(t, x, p, "first lands late", false)
	h8Redo(t, x)
	h8Check(t, x, p, "redo", true)
}
