package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Final review of rule W, cut version (e3613b7df).
//
// lookLanded's "content seen" case commits a reopen with
// reopenCommitLocked(id, d.at, ...): it passes the folder held NOW, not
// the one its own read went through, so the guard "d.at != held" can never
// fail there. A look that read the old folder's file before the removal
// and lands after another look reopened the new folder "commits" the old
// file: base is set to the old entry again and d.reopened is cleared. No
// later merge can move base then, and the save's question is the
// create-only one, whose answer the file there refuses: asked for ever
// (the loop e3613b7df's own message calls a bug), with a clean merge done.
func TestZZRWF4StaleLookLandingAfterAReopenEndsItAndTheSaveLoops(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "one\ntwo\n")
	d, st := slOpen(t, p)
	r39Type(t, d, "one", "MINE ")

	// look 1 reads the file through the folder held, and is held before
	// it lands
	hook, held, release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { hook() }
	st.mu.Unlock()
	look1 := zzLook(d)
	s3fWait(t, held, "look 1's read")

	// a branch switch and back: the folder removed and made again
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "one\nTWO\n")
	<-zzLook(d) // look 2 reopens
	if _, re, _ := reopenBase(d); !re {
		t.Fatal("premise: look 2 reopened the folder made again")
	}
	close(release)
	<-look1
	st.mu.Lock()
	st.onAfterRd = nil
	st.mu.Unlock()

	// the editor's next looks and merges: theirs comes in with no clash
	reopenLook(t, d, false)
	reopenLook(t, d, false)
	r39Until(t, d, "theirs merged", func() bool { return r39Text(d) == "MINE one\nTWO\n" })
	d.WaitSave()

	// as TestRuleWReopenMergeWithNoClashMovesBase: the save writes
	if asked, _ := reopenSave(d); !asked {
		return
	}
	for i := 0; i < 3; i++ {
		reopenLook(t, d, false)
		asked, why := reopenSave(d)
		if !asked {
			return
		}
		if i == 2 {
			_, re, _ := reopenBase(d)
			t.Fatalf("a clean reopen merge is in the buffer (%q), yet the save and three answers are all refused, file %q (reopened %v): %q",
				r39Text(d), readFile(t, p), re, why)
		}
	}
}
