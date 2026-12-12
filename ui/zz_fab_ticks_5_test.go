package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Found with the probes of zz_fab_ticks_wip_5_test.go. A refusal, so on the
// safe side: no tick is shown that was not given. What is false is the
// sentence, and the review cannot be finished until the reload key.
//
// The person: has the review open on a three-file change. The agent deletes
// one of the changed files and the review takes that in by itself (here the
// host says the file changed, Workspace.CheckDisk; the same after the watch
// of another file's write, and whether or not the item was ticked before:
// run as probes). The file's item is now "deleted", open. He ticks it.
//
// He sees: "Unsaved changes — save to tick". No tab has unsaved edits and
// there is nothing to save; the item stays open through more frames and a
// second press. The reload key cures it: the same press then ticks.
//
// Cause, not read to the end: for that item both guards of markItem say
// changed (changedFolded and zeroTextTabChanged, seen in the probe) though
// no tab is modified; the reload key builds whole and they clear.
func TestZZFabTicks5DeletedFileItemRefusesTickAsUnsaved(t *testing.T) {
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "d.txt": "d1\nd2\nd3\n", "k.txt": "k1\nk2\n"})
	r.write("d.txt", "d1\nD2\nd3\n")
	r.write("k.txt", "k1\nK2\n")
	r.open("n.txt")
	defer r.close()
	w := r.l.W
	if err := os.Remove(filepath.Join(r.root, "d.txt")); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk("d.txt")
	r.rest()
	if bad := r.oracle(); len(bad) > 0 {
		t.Fatalf("premise: the delete was not brought in: %v", bad)
	}
	for _, tb := range w.tabs {
		if tb.doc.Modified() {
			t.Fatalf("premise: tab %s has unsaved edits", tb.path)
		}
	}
	press := func() (reviewdoc.State, string) {
		its := r.items("d.txt")
		if len(its) != 1 {
			t.Fatalf("premise: %d items of d.txt", len(its))
		}
		r.s.frame()
		w.markItem(its[0])
		r.s.settle()
		cur, _ := w.rv.shown.Item(its[0].Content)
		return cur.State, w.Message()
	}
	st, msg := press()
	if st != reviewdoc.Reviewed {
		t.Errorf("the deleted file's item did not take a tick: state %v, strip %q, header %q; no tab has unsaved edits", st, msg, r.cov())
	}
	if st != reviewdoc.Reviewed {
		for start := time.Now(); time.Since(start) < 2*time.Second; {
			r.s.frame()
			time.Sleep(10 * time.Millisecond)
		}
		st, msg = press()
		t.Logf("2 s later, pressed again: state %v, strip %q", st, msg)
		r.reload()
		st, msg = press()
		t.Logf("after the reload key, pressed again: state %v, strip %q", st, msg)
		if st != reviewdoc.Reviewed {
			t.Errorf("the reload key did not cure it: state %v, strip %q", st, msg)
		}
	}
}
