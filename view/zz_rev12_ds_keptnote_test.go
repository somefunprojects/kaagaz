package view

// Save review 12 (independent review). Finding 2: "your text kept" is not
// recomputed by the save that ended it.
//
// The fix's rule (DECISIONS, "the save rule" 6) says MergeNote's "your text
// kept" lines are computed from the saved revision, the buffer and the file,
// so a later merge keeps them. A save is not a merge: its success clears the
// wait (newEpisode) but leaves ext.note. After the person's cmd-S the file
// is exactly the buffer, the agent's change at that line is gone from both,
// and the strip still says "your text kept over the agent's change at lines
// 2 (cmd-2 reviews it)": a warning about an overwritten change, and a review
// key that would show nothing. Recomputed then, the kept set is empty.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ds12Settle(t *testing.T, read, cut time.Duration) {
	or, oc := settleRead, settleCut
	settleRead, settleCut = read, cut
	t.Cleanup(func() { settleRead, settleCut = or, oc })
}

func TestZZDS12KeptNoteSurvivesTheSaveThatEndedIt(t *testing.T) {
	ds12Settle(t, 5*time.Millisecond, 2*time.Second)
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\nthree\n")
	d := r39Open(t, p)
	r39Type(t, d, "two", "MINE ")

	writeAside(t, p, "one\ntwo agent\nthree\n")
	r39Until(t, d, "the change meets the typing and is kept", func() bool {
		return strings.Contains(d.MergeNote(), "kept")
	})

	d.Save(false)
	d.WaitSave()
	if d.Modified() {
		st, why := d.Status()
		t.Fatalf("the save did not save: state %d %q", st, why)
	}
	disk := readFile(t, p)
	if disk != r39Text(d) || !strings.Contains(disk, "MINE") {
		t.Fatalf("setup: file %q buffer %q", disk, r39Text(d))
	}

	if note := d.MergeNote(); strings.Contains(note, "kept") || strings.Contains(note, "agent changed") {
		t.Errorf("the file is exactly the buffer %q: none of the agent's change is left to review and nothing is kept over it, yet the strip still says %q", disk, note)
	}
}
