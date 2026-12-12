package view

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// PROMISE (R39, DECISIONS 17.3 and 17.6): a merge of a change on disk is
// applied only against the revision it was computed from; a keystroke that
// lands between that head check and the commit is kept, never joined with
// the agent's text inside one line, and the merge is computed again.
// This is the deterministic form of the reviewer tests in
// zz_review3_merge_test.go (TestZZReview3MergeSecondKeystrokeKeepsTheJoinedText
// and TestZZReview3MergeJoinedRevisionIsPublished), which race for the
// window and usually skip: the seam mergeBeforeCommit lands one keystroke in
// the window of the first try and a second one in the window of the retry.
func TestKeystrokeBetweenHeadCheckAndCommitIsKept(t *testing.T) {
	oldSettle := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = oldSettle })

	base, theirs := r3texts(400)
	rs := &r1mReadSignal{scriptStore: &scriptStore{data: []byte(base)}}
	d := r1mOpen(t, rs)

	var calls, missed atomic.Int32
	mergeBeforeCommit = func(hd *Document) {
		if hd != d {
			return
		}
		switch calls.Add(1) {
		case 1: // the first keystroke: start of line 0, which the agent changed
			if !r3type(d, 0, "M") {
				missed.Add(1)
			}
		case 2: // the second, in the retry's window: start of line 4, also the agent's
			at := strings.Index(d.Buf.Snapshot().Text().String(), "line 4 of the file")
			if at < 0 || !r3type(d, at, "#") {
				missed.Add(1)
			}
		}
	}
	t.Cleanup(func() { mergeBeforeCommit = nil })

	var joinedRev atomic.Uint64
	cancel := d.Buf.Subscribe(func(ev buffer.Event) {
		if ev.Entry.Actor != Agent {
			return
		}
		for _, line := range strings.Split(ev.After.Text().String(), "\n") {
			typed := strings.HasPrefix(line, "M") || strings.HasPrefix(line, "#")
			if typed && strings.Contains(line, "by the agent") {
				joinedRev.CompareAndSwap(0, uint64(ev.Entry.Rev))
			}
		}
	})
	defer cancel()

	rs.set(theirs)
	d.CheckDisk()
	if !d.CanMergeDisk() {
		t.Fatalf("setup: nothing to merge")
	}
	d.MergeDisk(Agent)
	d.WaitSave()
	r1mPoll(d)

	if missed.Load() > 0 {
		t.Fatalf("setup: a keystroke in the window was not applied")
	}
	if r := joinedRev.Load(); r != 0 {
		t.Fatalf("the agent's entry at revision %d joined a keystroke and the agent's text inside one line", r)
	}
	lines := strings.Split(d.Buf.Snapshot().Text().String(), "\n")
	if lines[0] != "Mline 0 of the file" {
		t.Errorf("line 0 = %q, want the first keystroke kept over the agent's change", lines[0])
	}
	if lines[4] != "#line 4 of the file" {
		t.Errorf("line 4 = %q, want the second keystroke kept over the agent's change", lines[4])
	}
	if lines[8] != "line 8 of the file, changed by the agent" {
		t.Errorf("line 8 = %q, want the agent's change brought in away from the typing", lines[8])
	}
	if st, reason := d.Status(); st == SaveDiskChanged {
		t.Errorf("state %d %q: the change on disk is still pending after the merge", st, reason)
	}
	if n := calls.Load(); n < 3 {
		t.Errorf("the merge reached its commit %d times; want the two windows and a try that commits", n)
	}
}
