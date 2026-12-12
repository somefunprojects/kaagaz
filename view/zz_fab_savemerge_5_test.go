package view

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Finding 5 (R40(a), R39 (1)): after a merge kept the person's line over
// the agent's, undoing that typing leaves the line as it was before either
// of them, and a save writes it over the agent's change.
//
// The person types on line 2; an agent changes line 2 and line 4 on disk.
// The merge brings in line 4 and keeps the person's line 2 (right). The
// person then undoes their typing: nothing of theirs is left. The buffer
// now shows line 2 as it was before the agent's change, a text nobody
// wrote since the file was last read; the tab stays unsaved; the note
// still says "kept your edits over agent change at lines 2"; no look or
// merge brings the agent's line in (the file is "seen"). Save all at quit
// (or cmd-S, or a send) then writes the old line over the agent's, with no
// saved note: the file matches what was "seen", so nothing counts as
// overwritten.
func TestZZFabSaveMerge5UndoAfterKeptLineThenSaveRevertsAgentLine(t *testing.T) {
	old := settleRead
	settleRead = 5 * time.Millisecond
	defer func() { settleRead = old }()

	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\nfour\n")
	d := fabOpen(t, p, buffer.Options{})
	fabType(t, d, "two", "mine ")
	agent := "one\nTWO by agent\nthree\nFOUR by agent\n"
	fabWrite(t, p, agent)
	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()
	if got, want := fabText(d), "one\nmine two\nthree\nFOUR by agent\n"; got != want {
		t.Fatalf("premise: merged buffer %q, want %q", got, want)
	}

	// the person takes their typing back: their only edit
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatal(err)
	}
	// every chance to bring the agent's line in: a look, a merge, their end
	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()
	buf, note, mod := fabText(d), d.MergeNote(), d.Modified()

	// Save all (the close prompt, a host's SaveAll): refuses only a file the
	// person is asked about
	if tk, ok := d.SaveTicket(true); ok {
		d.WaitTicket(context.Background(), tk)
	}
	d.WaitSave()

	if got := fabDisk(t, p); !strings.Contains(got, "TWO by agent") {
		t.Errorf("with no edit of the person's left, a save wrote the pre-agent line 2 over the agent's change:\n disk  %q\n agent %q\n before the save: buffer %q, modified %v, merge note %q; after it: saved note %q",
			got, agent, buf, mod, note, d.SavedNote())
	}
}
