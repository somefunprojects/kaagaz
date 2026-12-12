package view

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review round 3 (rv/keptnote-r3): missing "overwrote agent change" note when
// the save overwrites an agent's deletion and an adjacent line was also edited.

// SMALL: the person edits lines 1 and 2; the agent deletes line 2. The merge
// keeps the person's edits ("kept your edits over agent change at lines 1-2").
// Saving writes "x one\nmine two\nthree\nfour\n" over "one\nthree\nfour\n":
// the agent's deletion of line 2 does NOT survive on disk, yet merge3.Overwritten
// returns nil (strict requires a pure insertion with no adjacent edit) and
// SavedNote is empty.
func TestZZKeptnote3SaveOverAgentDeletionWithAdjacentEditSaysOverwrite(t *testing.T) {
	kn3Settle(t, 5*time.Millisecond)
	p := filepath.Join(t.TempDir(), "f.txt")
	kn3Write(t, p, "one\ntwo\nthree\nfour\n")
	d := kn3Open(t, filestore.Local{Poll: time.Hour}, p)

	kn3ReplaceText(t, d, "one\n", "x one\n")
	kn3ReplaceText(t, d, "two\n", "mine two\n")

	// Agent deletes line 2.
	kn3Write(t, p, "one\nthree\nfour\n")
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: merge did not start")
	}
	d.WaitSave()
	if n := d.MergeNote(); !strings.Contains(n, "kept your edits over agent change") {
		t.Fatalf("premise: merge note %q", n)
	}

	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()
	if got, want := kn3Disk(t, p), "x one\nmine two\nthree\nfour\n"; got != want {
		t.Fatalf("premise: disk %q, want %q", got, want)
	}
	if n := d.SavedNote(); !strings.Contains(n, "overwrote agent change") {
		t.Errorf("SavedNote %q, want it to report overwriting the agent's deletion of line 2", n)
	}
}
