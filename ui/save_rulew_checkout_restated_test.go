package ui

import (
	"strings"
	"testing"
	"time"
)

// Restates TestR109GitCheckoutRecreatesFolderThenSave and
// TestR109GitCheckoutRecreatesFolderSaveAtOnce (r109_save_identity_test.go,
// unedited): their "keep mine" wrote the tab's text over the file the
// branch switch brought back, which only the overwrite exception allowed;
// the front's final ruling (2026-12-04) dropped it: no answer writes over
// a file that exists. A tab with unsaved edits whose file came back with
// clashing lines asks on every save until Reload or Save As.

func TestRuleWRestatedGitCheckoutRecreatesFolderThenSaveAsks(t *testing.T) {
	w, s, root := r109Workspace(t, r109Repo(t))
	tb := r109Edit(t, w, s, "dir/a.go", "MINE ")
	r109Git(t, root, "checkout", "-q", "nodir")
	r109Git(t, root, "checkout", "-q", "other")
	time.Sleep(100 * time.Millisecond)
	s.settle()
	r109Save(s, tb)
	r109Asked(t, w, tb, "dir/a.go", "MINE ")
	// Option B (2026-12-04): after the clash read succeeded, cmd-S #1 arms
	// Overwrite with exact labels "Overwrite" and "Reload" in the key strip,
	// and cmd-S #2 overwrites the clashing file.
	hints := strings.Join(w.Hints(), " | ")
	if !strings.Contains(hints, " Overwrite") || !strings.Contains(hints, " Reload") || strings.Contains(hints, "keep mine") || strings.Contains(hints, "Save again") {
		t.Fatalf("clash Overwrite hints = %q", hints)
	}
	r109KeepMine(t, s, tb, root, "dir/a.go", "MINE base\n")
}

func TestRuleWRestatedGitCheckoutRecreatesFolderSaveAtOnceAsks(t *testing.T) {
	w, s, root := r109Workspace(t, r109Repo(t))
	tb := r109Edit(t, w, s, "dir/a.go", "MINE ")
	r109Git(t, root, "checkout", "-q", "nodir")
	r109Git(t, root, "checkout", "-q", "other")
	r109Save(s, tb)
	r109Asked(t, w, tb, "dir/a.go", "MINE ")
	// Option B (2026-12-04, edited by the manager at land): the save came at
	// once, before the reopen's read. Each later press asks, or writes the
	// tab's text only when the question already showing offered Overwrite
	// (a read succeeded first); whether that read lands before press #2 is
	// timing. Never "Save again", never another write.
	for i := range 3 {
		offered := strings.Contains(strings.Join(w.Hints(), " | "), " Overwrite")
		r109Save(s, tb)
		got, _ := r109Read(root, "dir/a.go")
		switch {
		case got == "theirs\n":
			if !tb.doc.Modified() || !tb.doc.DiskConflict() {
				st, why := tb.doc.Status()
				t.Fatalf("cmd-S #%d: neither written nor asked: %v %q", i+2, st, why)
			}
		case got == "MINE base\n" && offered:
			return // the person answered Overwrite to a shown question
		default:
			t.Fatalf("cmd-S #%d wrote dir/a.go %q (Overwrite offered before: %v)", i+2, got, offered)
		}
	}
}
