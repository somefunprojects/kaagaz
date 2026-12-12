package view

// Review 3 of the save path and the disk merge (the first after the fix
// round a825648). Scripted store only: no file is touched. Each test
// states the promise, what happens instead, and the class it belongs to.

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// r3texts: a file of n lines, and the agent's version of it: the end of
// every fourth line rewritten (line 0 among them).
func r3texts(n int) (base, theirs string) {
	var b, th strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d of the file\n", i)
		if i%4 == 0 {
			fmt.Fprintf(&th, "line %d of the file, changed by the agent\n", i)
		} else {
			fmt.Fprintf(&th, "line %d of the file\n", i)
		}
	}
	return b.String(), th.String()
}

// r3type is a keystroke from another goroutine: no t.Fatal. It reports
// whether the text was inserted.
func r3type(d *Document, at int, text string) bool {
	cur := d.Buf.Snapshot()
	if at > cur.Text().Len() {
		return false
	}
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: at, End: at, Text: text})
	if err != nil {
		return false
	}
	res, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew})
	return err == nil && len(res.Conflicts) == 0 && !res.Applied.IsEmpty()
}

func r3firstLine(s *buffer.Snapshot) string {
	first, _, _ := strings.Cut(s.Text().String(), "\n")
	return first
}

// r3joined: line 0 holds the human's keystroke and the agent's rewrite.
// The merge works by lines and refuses a change of the agent's that meets
// a line the human changed, so no text that a merge may produce has both.
func r3joined(line string) bool {
	return strings.HasPrefix(line, "M") && strings.Contains(line, "by the agent")
}

// r3race runs MergeDisk against one keystroke at the start of line 0,
// typed at a moment spread over the merge, until an entry of the agent's
// makes a revision in which line 0 is joined, or trials are used up.
// onJoin, if set, is called from inside the delivery of that entry: the
// moment between the joined commit and what applyExact does next.
func r3race(t *testing.T, trials int, onJoin func(d *Document, ev buffer.Event)) (d *Document, joinedRev buffer.Rev, tried int) {
	t.Helper()
	old := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = old })
	base, theirs := r3texts(400)
	for trial := range trials {
		rs := &r1mReadSignal{scriptStore: &scriptStore{data: []byte(base)}}
		d := r1mOpen(t, rs)
		var joined atomic.Uint64
		cancel := d.Buf.Subscribe(func(ev buffer.Event) {
			if ev.Entry.Actor == Agent && joined.Load() == 0 && r3joined(r3firstLine(ev.After)) {
				joined.Store(uint64(ev.Entry.Rev))
				if onJoin != nil {
					onJoin(d, ev)
				}
			}
		})
		rs.set(theirs)
		d.CheckDisk()
		if !d.CanMergeDisk() {
			t.Fatalf("setup: nothing to merge")
		}
		read := rs.arm()
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-read
			// spread over the merge: 0 to about 400 µs in 2 µs steps
			for range (trial % 200) * 40 {
				_ = time.Now()
			}
			r3type(d, 0, "M")
		}()
		d.MergeDisk(Agent)
		d.WaitSave()
		wg.Wait()
		cancel()
		if r := buffer.Rev(joined.Load()); r != 0 {
			return d, r, trial + 1
		}
		d.Close()
	}
	return nil, 0, trials
}

// PROMISE (MergeDisk's comment, DECISIONS 27): "Nothing is merged inside a
// line"; a merge is applied only against the revision it was computed
// from. DECISIONS 27 admits the limit: a keystroke between applyExact's
// head check and the commit is rebased by byte overlap, the joined text
// "exists for a moment, as a revision and its inverse".
// WHAT THIS SHOWS: that moment is not private. The joined revision is a
// committed log entry: it is delivered to every subscriber (the editor
// view, the history, the agent port's outbox, which posts it to agents),
// and SnapshotAt returns it afterwards for anyone who asks. An agent that
// reads the buffer on that event is handed text nobody wrote.
// CLASS: an operation that must be atomic at one revision is built from
// "apply, look, take back" on a log that publishes every step.
// SEVERITY: silent merge (transient; permanent in the next test).
func TestZZReview3MergeJoinedRevisionIsPublished(t *testing.T) {
	d, rev, tried := r3race(t, 3000, nil)
	if d == nil {
		t.Skipf("the keystroke never landed between the head check and the commit in %d trials", tried)
	}
	s, err := d.Buf.SnapshotAt(rev)
	line := ""
	if err == nil {
		line = r3firstLine(s)
	}
	t.Fatalf("trial %d: the agent's entry at revision %d was delivered to subscribers with line 1 = %q: "+
		"the human's keystroke and the agent's edit joined inside one line. SnapshotAt(%d) still returns it (%v). Buffer now: %q, note %q",
		tried, rev, line, rev, err == nil && r3joined(line), r3firstLine(d.Buf.Snapshot()), d.MergeNote())
}

// PROMISE: the same, and applyExact's own: it "reports false, leaving the
// text as it was".
// WHAT THIS SHOWS: the taking back is itself an Apply against a revision
// that may be stale, with its result ignored. A second keystroke that
// lands inside the agent's text between the joined commit and the inverse
// (that gap holds the delivery of the joined entry to every subscriber,
// two SnapshotAt and a whole merge3.Merge of the file, so it is far wider
// than the first one) makes the inverse conflict; AllOrNothing applies
// none of it; the joined text stays in the buffer for good, for every line
// the agent changed, while the note says "trying again" and the next
// comparison says the change on disk conflicts and "nothing was brought
// in".
// CLASS: the same; plus an unchecked buffer.Result (see the Reload test).
// SEVERITY: silent merge.
func TestZZReview3MergeSecondKeystrokeKeepsTheJoinedText(t *testing.T) {
	typed := false
	d, rev, tried := r3race(t, 3000, func(d *Document, ev buffer.Event) {
		// the human goes on typing, now inside what the agent just wrote
		at := strings.Index(ev.After.Text().String(), "by the agent")
		typed = r3type(d, at+3, "#")
	})
	if d == nil {
		t.Skipf("the first keystroke never landed between the head check and the commit in %d trials", tried)
	}
	if !typed {
		t.Fatalf("setup: the second keystroke was not applied")
	}
	r1mPoll(d) // "the next call compares again"
	text := d.Buf.Snapshot().Text().String()
	if n := strings.Count(text, "agent"); n > 0 {
		st, reason := d.Status()
		t.Fatalf("trial %d (joined at revision %d): after two keystrokes during one merge the buffer keeps the agent's text in %d lines, "+
			"joined with the typing in line 1 = %q; state %d %q, conflict shown %v, note %q",
			tried, rev, n, r3firstLine(d.Buf.Snapshot()), st, reason, d.DiskConflict(), d.MergeNote())
	}
}

// PROMISE (DECISIONS 27, review 1 findings 2 and 7): a content that looks
// cut short "is neither merged nor called a conflict until it has been on
// disk for settleCut"; every content is read twice before it is believed.
// WHAT THIS SHOWS: what MergeDisk remembers about a content (cut, cutSince,
// stable) is keyed by its hash and cleared only by a successful merge. A
// truncated file always has the same hash. Once one truncation was seen
// and the episode ended any other way (here: the writer put the old
// content back; a reload, an overwrite or a standing conflict do the
// same), every later truncate-then-write is believed on the first read:
// no second read (it is "stable"), no wait (it is "due" since the first
// episode). With unsaved typing it is announced as a CONFLICT at once;
// without, the buffer is emptied at once.
// CLASS: remembered facts about "this content" outlive the write they
// were observed in (hash equality taken for "the same event").
// SEVERITY: silent merge of a half-written file / false conflict (review
// 1 findings 2 and 7 again, by another path).
func TestZZReview3MergeSecondTruncationIsBelievedAtOnce(t *testing.T) {
	old := settleCut
	settleCut = 100 * time.Millisecond
	defer func() { settleCut = old }()
	const file = "one\ntwo\nthree\nfour\nfive\n"
	for _, typing := range []bool{true, false} {
		s := &scriptStore{data: []byte(file)}
		d := r1mOpen(t, s)
		s.set("") // a writer truncates
		r1mPoll(d)
		if got := r1mText(d); got != file || d.DiskConflict() {
			t.Fatalf("setup: first truncation: %q conflict %v", got, d.DiskConflict())
		}
		s.set(file) // and writes what was there
		r1mPoll(d)
		if st, _ := d.Status(); st == SaveDiskChanged {
			t.Fatalf("setup: the old content is back, state still CHANGED ON DISK")
		}
		time.Sleep(150 * time.Millisecond) // any later moment
		want := file
		if typing {
			r1mType(t, d, 0, "mine ")
			want = "mine " + file
		}
		s.set("") // the next write starts: O_TRUNC, seen by the poll
		r1mPoll(d)
		if got := r1mText(d); got != want || d.DiskConflict() {
			t.Errorf("typing=%v: a file truncated a moment ago (settleCut not passed, read once) was believed complete: buffer %q, conflict announced %v, note %q",
				typing, got, d.DiskConflict(), d.MergeNote())
		}
		s.set("one\ntwo\nthree\nfour\nFIVE by agent\n")
		r1mPoll(d)
		d.Close()
	}
}
