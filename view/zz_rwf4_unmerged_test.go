package view

import (
	"strings"
	"sync/atomic"
	"testing"
)

// Final review of rule W, cut version (e3613b7df).
//
// The one exception, as promised: "when a reopen merge clashes, base does
// not move; the save asks and names the file; the answer writes over
// exactly that file". The code raises the overwrite question for more than
// a clashed merge: placeForSave offers it whenever the held folder is
// Removed, or reopened with base unmoved, whatever a merge did or did not
// do. So its answer writes over a file none of whose text was ever merged
// into the buffer.

// No look and no merge at all: the folder was removed and made again with
// an unrelated a.go. cmd-S asks (naming the file); the answer writes the
// tab's text over a file the tab never read a byte of. Outside the
// exception as worded (no reopen, no merge, no clash).
func TestZZRWF4AnswerWritesOverAFileNoMergeEverRead(t *testing.T) {
	const theirs = "package other\n\n// nothing of this was ever in the tab\n"
	d, _, _, p, _ := reopenTab(t, theirs)
	if asked, why := reopenSave(d); !asked || readFile(t, p) != theirs {
		t.Fatalf("premise: cmd-S #1 asks and writes nothing: asked %v %q", asked, why)
	}
	if _, re, _ := reopenBase(d); re {
		t.Fatal("premise: no look reopened the folder")
	}
	if strings.Contains(r39Text(d), "other") {
		t.Fatalf("premise: nothing of theirs is in the buffer: %q", r39Text(d))
	}
	asked, why := reopenSave(d) // the answer
	if got := readFile(t, p); got != theirs {
		t.Fatalf("the answer wrote over a file no merge ever read (no reopen, no clash): file %q; asked %v %q", got, asked, why)
	}
}

// A reopen whose merge was aborted by typing (nothing of theirs brought
// in, base unmoved): the save asks with the overwrite question, and the
// answer writes over the file. The merge did not clash: it never committed.
func TestZZRWF4AnswerWritesOverAFileWhoseMergeWasAborted(t *testing.T) {
	const theirs = "one\nTWO\n"
	d, _, _, p, old := reopenTab(t, theirs)
	var typing atomic.Bool
	typing.Store(true)
	mergeBeforeCommit = func(hd *Document) {
		if hd == d && typing.Load() {
			r3type(d, 0, "x")
		}
	}
	t.Cleanup(func() { mergeBeforeCommit = nil })
	defer typing.Store(false)
	reopenLook(t, d, true)
	if strings.Contains(r39Text(d), "TWO") || !strings.HasPrefix(r39Text(d), "x") {
		t.Fatalf("premise: the merge was aborted by typing: %q", r39Text(d))
	}
	if b, _, _ := reopenBase(d); !sameBase(b, old) {
		t.Fatalf("premise: base unmoved: %+v", b)
	}
	if asked, why := reopenSave(d); !asked || readFile(t, p) != theirs {
		t.Fatalf("premise: cmd-S #1 asks and writes nothing: asked %v %q", asked, why)
	}
	if strings.Contains(r39Text(d), "TWO") {
		t.Skipf("the merge came in meanwhile: %q", r39Text(d))
	}
	asked, why := reopenSave(d) // the answer
	if got := readFile(t, p); got != theirs {
		t.Fatalf("the answer wrote over a file whose merge was aborted, not clashed (theirs never shown): file %q; asked %v %q", got, asked, why)
	}
}
