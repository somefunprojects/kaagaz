package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Review round 1 (rv/keptnote-r1): false "overwrote agent change at lines N"
// notes when a save writes to a file that no longer holds the merged agent
// change (deleted, replaced with non-text, rewritten by the agent before the
// save, or recreated in a replaced directory under R109).

// BIG: after a merge kept line 2 over an agent's change, the file is deleted
// on disk and the person answers the "deleted" prompt with cmd-S to recreate
// it. No file existed on disk; the save created a new file and overwrote no
// agent change, yet SavedNote and the strip warn "overwrote agent change at
// lines 2".
func TestZZKeptnote1DeletedFileRecreatedClaimsNoAgentOverwrite(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	d, p := okKept(t, "one\nTWO by agent\nthree\nfour\n")

	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if st, why := d.Status(); st != SaveDiskChanged || !d.DiskConflict() || !strings.Contains(why, "deleted") {
		t.Fatalf("premise: status (%v, %q), conflict %v", st, why, d.DiskConflict())
	}

	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()

	if got, want := fabDisk(t, p), "one\nmine two\nthree\nfour\n"; got != want {
		t.Fatalf("premise: disk %q, want %q", got, want)
	}
	if st, why := d.Status(); st != SaveSaved {
		t.Fatalf("premise: status (%v, %q), want SaveSaved", st, why)
	}
	if n := d.SavedNote(); strings.Contains(n, "overwrote agent change") {
		ed := NewEditor(d, port.FontSpec{Family: "Mono", Size: 14})
		strip, warn := ed.notes()
		t.Errorf("recreating a deleted file falsely claimed agent overwrite: SavedNote %q, strip %q (warn %v)", n, strip, warn)
	}
}

// BIG: after a merge kept line 2 over an agent's change, the file is replaced
// with non-text (binary) bytes. The person answers the non-text conflict with
// cmd-S to overwrite the binary file. The agent's text was already gone before
// the save, yet SavedNote warns "overwrote agent change at lines 2".
func TestZZKeptnote1BinaryFileReplacedClaimsNoAgentOverwrite(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	d, p := okKept(t, "one\nTWO by agent\nthree\nfour\n")

	if err := os.WriteFile(p, []byte{0x00, 0x01, 0x02, 0x03, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	// First cmd-S sees non-text on disk and asks the person.
	if !d.Save(false) {
		t.Fatal("premise: first save did not start")
	}
	d.WaitSave()
	if st, why := d.Status(); st != SaveDiskChanged || !d.DiskConflict() || !strings.Contains(why, "non-text") {
		t.Fatalf("premise: status (%v, %q), conflict %v", st, why, d.DiskConflict())
	}

	// Second cmd-S answers the binary conflict.
	if !d.Save(false) {
		t.Fatal("premise: second save did not start")
	}
	d.WaitSave()

	if got, want := fabDisk(t, p), "one\nmine two\nthree\nfour\n"; got != want {
		t.Fatalf("premise: disk %q, want %q", got, want)
	}
	if st, why := d.Status(); st != SaveSaved {
		t.Fatalf("premise: status (%v, %q), want SaveSaved", st, why)
	}
	if n := d.SavedNote(); strings.Contains(n, "overwrote agent change") {
		t.Errorf("overwriting a non-text file falsely claimed agent overwrite: SavedNote %q", n)
	}
}

// BIG: after a merge kept line 2 over an agent's change, the agent writes
// again before the save (unmerged), reverting line 2 back to "two" and
// changing line 4 instead. The save overwrites that newer file under R39:
// line 2 on disk held no agent change, yet SavedNote names "lines 2".
func TestZZKeptnote1AgentRevertedLineBeforeSaveDoesNotClaimItWasOverwritten(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	d, p := okKept(t, "one\nTWO by agent\nthree\nfour\n")

	// Agent's later write reverts line 2 and edits line 4 (not yet merged).
	fabWrite(t, p, "one\ntwo\nthree\nFOUR by agent\n")

	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()

	if got, want := fabDisk(t, p), "one\nmine two\nthree\nfour\n"; got != want {
		t.Fatalf("premise: disk %q, want %q", got, want)
	}
	if st, why := d.Status(); st != SaveSaved {
		t.Fatalf("premise: status (%v, %q), want SaveSaved", st, why)
	}
	if n := d.SavedNote(); strings.Contains(n, "overwrote agent change at lines 2") {
		t.Errorf("save falsely claimed it overwrote an agent change at lines 2 after disk reverted line 2: SavedNote %q", n)
	}
}

// BIG: after a merge kept line 2 over an agent's change, the agent writes the
// person's exact text to disk before the save. The store sees cur == new and
// returns filestore.Already (writing nothing at all), yet SavedNote warns
// "overwrote agent change at lines 2".
func TestZZKeptnote1AgentWroteSameTextBeforeSaveClaimsNoAgentOverwrite(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	d, p := okKept(t, "one\nTWO by agent\nthree\nfour\n")

	// Disk now holds the exact text of the person's buffer.
	fabWrite(t, p, "one\nmine two\nthree\nfour\n")

	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()

	if got, want := fabDisk(t, p), "one\nmine two\nthree\nfour\n"; got != want {
		t.Fatalf("premise: disk %q, want %q", got, want)
	}
	if st, why := d.Status(); st != SaveSaved {
		t.Fatalf("premise: status (%v, %q), want SaveSaved", st, why)
	}
	if n := d.SavedNote(); strings.Contains(n, "overwrote agent change") {
		t.Errorf("save over identical bytes on disk falsely claimed agent overwrite: SavedNote %q", n)
	}
}

// BIG: after a merge kept line 2 over an agent's change, the containing
// directory is replaced (R109 away). The person confirms cmd-S to create a
// brand-new file in the new directory; the agent's file in the old directory
// is untouched, yet SavedNote warns "overwrote agent change at lines 2".
func TestZZKeptnote1DirReplacedNewFileClaimsNoAgentOverwrite(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	root := t.TempDir()
	dir := filepath.Join(root, "sub")
	oldDir := filepath.Join(root, "sub-old")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "f.txt")
	agent := "one\nTWO by agent\nthree\nfour\n"
	fabWrite(t, p, "one\ntwo\nthree\nfour\n")
	d := fabOpen(t, p, buffer.Options{})
	fabType(t, d, "two", "mine ")
	fabWrite(t, p, agent)
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: merge did not start")
	}
	d.WaitSave()
	if n := d.MergeNote(); !strings.Contains(n, "kept your edits over agent change at lines 2") {
		t.Fatalf("premise: merge note %q", n)
	}

	// Replace the directory with a brand-new empty directory.
	if err := os.Rename(dir, oldDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	// First cmd-S is refused with the R109 away prompt.
	if !d.Save(false) {
		t.Fatal("premise: first save did not start")
	}
	d.WaitSave()
	if st, why := d.Status(); st != SaveDiskChanged || !d.DiskConflict() {
		t.Fatalf("premise: expected R109 away conflict, got (%v, %q), conflict %v", st, why, d.DiskConflict())
	}

	// Second cmd-S creates a new file in the new directory.
	if !d.Save(false) {
		t.Fatal("premise: second save did not start")
	}
	d.WaitSave()

	if got, want := fabDisk(t, p), "one\nmine two\nthree\nfour\n"; got != want {
		t.Fatalf("premise: new dir disk %q, want %q", got, want)
	}
	if got := fabDisk(t, filepath.Join(oldDir, "f.txt")); got != agent {
		t.Fatalf("premise: old dir file changed: %q", got)
	}
	if st, why := d.Status(); st != SaveSaved {
		t.Fatalf("premise: status (%v, %q), want SaveSaved", st, why)
	}
	if n := d.SavedNote(); strings.Contains(n, "overwrote agent change") {
		t.Errorf("creating a new file in a replaced directory falsely claimed agent overwrite: SavedNote %q", n)
	}
}
