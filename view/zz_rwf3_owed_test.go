package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Third review re-check of rule W (998f3a93d), open
// questions (b) and (c).

// (c) Fix 4: "a look that gave way to a running save was dropped; it now
// runs when that flight ends". end takes the owed look and runs it with
// the flight still installed; a look that gives way DURING that owed look
// (or the merge after it) sets lookOwed again, after end has taken it, and
// nothing runs it: the flight ends, the change it was about is not seen
// until another event or the poll, and lookOwed stays set for some later
// flight. The same drop the fix was for, one step later.
func TestZZRWF3LookGivingWayDuringTheOwedLookIsDropped(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "a.go")
	writeAside(t, p, "base\n")
	d, st := slOpen(t, p)
	r39Type(t, d, "base", "mine ")

	var inReplace, afterReplace atomic.Bool
	var once atomic.Bool
	st.mu.Lock()
	st.onReplace = func(context.Context, string, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error, bool) {
		inReplace.Store(true)
		d.CheckDisk() // an event under the save: gives way, owed (fix 4)
		afterReplace.Store(true)
		return filestore.Result{}, nil, false
	}
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
		if !afterReplace.Load() || !once.CompareAndSwap(false, true) {
			return
		}
		// the owed look has read the file (the save's bytes). Now another
		// program writes it, and its event arrives: the flight is still
		// installed, so this look gives way too.
		writeAside(t, p, "theirs, written under the owed look\n")
		d.CheckDisk()
	}
	st.mu.Unlock()

	d.Save(false)
	d.WaitSave()
	st.mu.Lock()
	st.onReplace, st.onAfterRd = nil, nil
	st.mu.Unlock()
	if !inReplace.Load() || !once.Load() {
		t.Fatalf("premise: the save's store call (%v) and the owed look's read (%v) both ran", inReplace.Load(), once.Load())
	}
	if got := readFile(t, p); got != "theirs, written under the owed look\n" {
		t.Fatalf("premise: the other program's write is on disk: %q", got)
	}
	d.mu.Lock()
	owed := d.lookOwed
	d.mu.Unlock()
	sv, why := d.Status()
	seen := d.DiskConflict() || strings.Contains(r39Text(d), "theirs")
	if !seen {
		t.Errorf("a look gave way to the flight and was not run when it ended: the file holds another program's text and the document says (%v, %q), modified=%v; lookOwed left set: %v", sv, why, d.Modified(), owed)
	}
	if owed {
		t.Errorf("lookOwed is set with nothing in flight: it is owed to no flight, and runs at the end of whatever starts next")
	}
}

// (b) Fix 3: "an empty file appearing at a new, empty tab's name becomes
// base". The tab has then read zero bytes, and holds R39's right over
// whatever the file holds next: a program that makes the file and then
// writes it (create, then write) is written over by the first cmd-S,
// unasked, when the look fell between its two steps. Before fix 3 the tab
// had no base and this cmd-S asked (the first review's
// TestZZRWFNewFileTabWritesOverAFileItNeverRead, by way of an empty file).
func TestZZRWF3EmptyFileAsBaseThenItsWriterFinishes(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "new.go")
	d, _ := slOpen(t, p)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644) // the other program's create
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d.CheckDisk() // the create's event
	d.WaitSave()
	d.mu.Lock()
	base := d.base.ok
	d.mu.Unlock()
	if !base {
		t.Skip("the empty file is not the base: fix 3 is not in")
	}
	r39Type(t, d, "", "mine\n")
	if _, err := f.WriteString("theirs, never read by this tab\n"); err != nil { // and its write
		t.Fatal(err)
	}
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "theirs, never read by this tab\n" {
		sv, why := d.Status()
		t.Fatalf("a new tab that read only an empty file wrote over text it never read: %q (%v, %q; note %q)", got, sv, why, d.SavedNote())
	}
	if !zzAsking(d) {
		sv, why := d.Status()
		t.Fatalf("not asked: (%v, %q)", sv, why)
	}
}

// (b) probe: an empty new tab; a LINK appears at its name, to an empty
// file in another folder. The look through the folder held reads zero
// bytes, the whole buffer. Whatever the base becomes, the other folder's
// file is not this tab's to write.
func TestZZRWF3EmptyLinkAtAnEmptyTabsNameIsNotWrittenThrough(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, other := filepath.Join(top, "dir"), filepath.Join(top, "other")
	for _, x := range []string{dir, other} {
		if err := os.Mkdir(x, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p, target := filepath.Join(dir, "new.go"), filepath.Join(other, "theirs.go")
	d, _ := slOpen(t, p)
	writeAside(t, target, "")
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	d.WaitSave()
	r39Type(t, d, "", "mine\n")
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, target); got != "" {
		sv, why := d.Status()
		t.Fatalf("the first cmd-S of a new tab wrote another folder's file through a link that appeared at its name: %q (%v, %q)", got, sv, why)
	}
}
