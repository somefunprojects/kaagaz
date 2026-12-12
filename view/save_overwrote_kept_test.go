package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// A save that writes the person's lines over an agent's change a merge kept
// them over says so in its own note: "overwrote agent change at lines N"
// (front's ruling, B and D of rv/fable-save-merge). The helpers are fab*
// (zz_fab_savemerge_2_test.go).

// okSettle shortens the merge's two reads for one test.
func okSettle(t *testing.T, d time.Duration) {
	old := settleRead
	settleRead = d
	t.Cleanup(func() { settleRead = old })
}

// okKept opens "one..four", types on line 2 and merges an agent's file;
// the merge keeps the person's line 2 over the agent's.
func okKept(t *testing.T, agent string) (*Document, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\nfour\n")
	d := fabOpen(t, p, buffer.Options{})
	fabType(t, d, "two", "mine ")
	fabWrite(t, p, agent)
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: the merge did not start")
	}
	d.WaitSave()
	if n := d.MergeNote(); !strings.Contains(n, "kept your edits over agent change at lines 2") {
		t.Fatalf("premise: merge note %q", n)
	}
	return d, p
}

const okOver2 = "overwrote agent change at lines 2"

// B: cmd-S pressed while the merge reads lands after it; its note names the
// line it wrote over, and the strip shows it.
func TestSaveQueuedBehindMergeSaysItOverwroteTheKeptLine(t *testing.T) {
	okSettle(t, 300*time.Millisecond)
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\nfour\n")
	d := fabOpen(t, p, buffer.Options{})
	fabType(t, d, "two", "mine ")
	fabWrite(t, p, "one\nTWO by agent\nthree\nfour\n")
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: the merge did not start")
	}
	if f := d.CloseState().Flight; f != FlightMerge {
		t.Fatalf("premise: the merge is not in flight (%v)", f)
	}
	if !d.Save(false) {
		t.Fatal("premise: the save was not taken")
	}
	d.WaitSave()
	if got := fabDisk(t, p); got != "one\nmine two\nthree\nfour\n" {
		t.Fatalf("premise: disk %q", got)
	}
	if n := d.SavedNote(); n != okOver2 {
		t.Errorf("saved note %q, want %q", n, okOver2)
	}
	ed := NewEditor(d, port.FontSpec{Family: "Mono", Size: 14})
	if s, warn := ed.notes(); !strings.Contains(s, "saved ("+okOver2+")") || !warn {
		t.Errorf("strip %q (warn %v), want it to name the overwrite", s, warn)
	}
}

// D: the person undoes their typing after the merge; Save all writes the
// pre-agent line 2 (a known limit) and its note says it overwrote it.
func TestSaveAfterUndoOfKeptLineSaysItOverwroteTheAgentChange(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	d, _ := okKept(t, "one\nTWO by agent\nthree\nFOUR by agent\n")
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatal(err)
	}
	if got := fabText(d); got != "one\ntwo\nthree\nFOUR by agent\n" {
		t.Fatalf("premise: buffer after undo %q", got)
	}
	tk, ok := d.SaveTicket(true) // Save all, the close prompt's Save
	if !ok {
		t.Fatal("premise: Save all refused the tab")
	}
	if o, why := d.WaitTicket(context.Background(), tk); o != SaveLanded {
		t.Fatalf("premise: ticket %v %q", o, why)
	}
	d.WaitSave()
	if n := d.SavedNote(); n != okOver2 {
		t.Errorf("saved note %q, want %q", n, okOver2)
	}
}

// A save after a merge that kept nothing of the person's over the agent's
// says nothing more than before.
func TestSaveAfterMergeWithNothingKeptHasNoNote(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\nfour\n")
	d := fabOpen(t, p, buffer.Options{})
	fabType(t, d, "two", "mine ")
	fabWrite(t, p, "one\ntwo\nthree\nFOUR by agent\n")
	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()
	if n := d.MergeNote(); strings.Contains(n, "kept") {
		t.Fatalf("premise: merge note %q", n)
	}
	d.Save(false)
	d.WaitSave()
	if n := d.SavedNote(); n != "" {
		t.Errorf("saved note %q, want none", n)
	}
}

// Lines typed above after the merge move the line named.
func TestSaveOverKeptLineNamesItWhereItIsNow(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	d, p := okKept(t, "one\nTWO by agent\nthree\nfour\n")
	fabType(t, d, "one", "zero\nhalf\n")
	d.Save(false)
	d.WaitSave()
	if got := fabDisk(t, p); got != "zero\nhalf\none\nmine two\nthree\nfour\n" {
		t.Fatalf("premise: disk %q", got)
	}
	if n, want := d.SavedNote(), "overwrote agent change at lines 4"; n != want {
		t.Errorf("saved note %q, want %q", n, want)
	}
}

// A kept line and a change on disk not brought in, both written over: one
// note, "overwrote" said once, the existing words kept. The lines are those
// of the bytes replaced: the agent's line 5, added since the merge, too.
func TestSaveOverKeptLineAndUnmergedChangeIsOneNote(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	d, p := okKept(t, "one\nTWO by agent\nthree\nfour\n")
	fabWrite(t, p, "one\nTWO by agent\nthree\nfour\nfive later\n") // not looked at: R39
	d.Save(false)
	d.WaitSave()
	if got := fabDisk(t, p); got != "one\nmine two\nthree\nfour\n" {
		t.Fatalf("premise: disk %q", got)
	}
	if n, want := d.SavedNote(), "overwrote agent change at lines 2, 5 and unmerged disk changes"; n != want {
		t.Errorf("saved note %q, want %q", n, want)
	}
}

// A save that fails claims no overwrite; the merge's note stands.
func TestFailedSaveOverKeptLineClaimsNoOverwrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write a read-only file")
	}
	okSettle(t, 5*time.Millisecond)
	d, p := okKept(t, "one\nTWO by agent\nthree\nfour\n")
	if err := os.Chmod(p, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(p, 0o600) })
	d.Save(false)
	d.WaitSave()
	if got := fabDisk(t, p); got != "one\nTWO by agent\nthree\nfour\n" {
		t.Fatalf("premise: the save wrote: disk %q", got)
	}
	if n := d.SavedNote(); strings.Contains(n, "overwrote") {
		t.Errorf("a failed save says %q", n)
	}
	if n := d.MergeNote(); !strings.Contains(n, "kept your edits over agent change at lines 2") {
		t.Errorf("merge note after a failed save %q", n)
	}
}

// The agent takes its line 2 back and changes line 4 before the save (R39):
// the note names line 4, what the replaced bytes held, not the kept line 2.
func TestSaveOverRevertedKeptLineNamesWhatItReplaced(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	d, p := okKept(t, "one\nTWO by agent\nthree\nfour\n")
	fabWrite(t, p, "one\ntwo\nthree\nFOUR by agent\n")
	d.Save(false)
	d.WaitSave()
	if got := fabDisk(t, p); got != "one\nmine two\nthree\nfour\n" {
		t.Fatalf("premise: disk %q", got)
	}
	if n, want := d.SavedNote(), "overwrote agent change at lines 4 and unmerged disk changes"; n != want {
		t.Errorf("saved note %q, want %q", n, want)
	}
}
