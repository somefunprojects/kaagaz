package view

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Finding 3 (R40(a), R39 (1)): a cmd-S pressed while a merge is under way
// writes the person's line over the agent's and no note ever says so.
//
// The person has typed on line 2 and not saved. An agent changes line 2 on
// disk. The merge starts (two reads settleRead apart); the person presses
// cmd-S meanwhile. The save is queued, the merge keeps the person's line
// (right, R40(a)), the queued save starts at the merge's end and lands, and
// its landing wipes the merge's note. A save straight over an unmerged
// change says "overwrote unmerged disk changes"; a merge alone says "kept
// your edits over agent change at lines 2". This order says neither: the
// agent's line is gone from the file with nothing on the strip at any
// frame after the keypress.
func TestZZFabSaveMerge3SaveQueuedBehindMergeDropsAgentLineUnsaid(t *testing.T) {
	old := settleRead
	settleRead = 300 * time.Millisecond // the merge's two reads: the window, held open
	defer func() { settleRead = old }()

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
	if !d.Save(false) { // cmd-S while the merge reads: queued behind it
		t.Fatal("premise: the save was not taken")
	}
	d.WaitSave()

	if got, want := fabDisk(t, p), "one\nmine two\nthree\nfour\n"; got != want {
		t.Fatalf("premise: the file holds %q, want the person's line over the agent's %q", got, want)
	}
	saved, merged := d.SavedNote(), d.MergeNote()
	if !strings.Contains(saved, "overwrote") && !strings.Contains(merged, "kept your edits") {
		st, why := d.Status()
		t.Errorf("the agent's change of line 2 was written over and nothing says so: saved note %q, merge note %q, state %d %q", saved, merged, st, why)
	}
}
