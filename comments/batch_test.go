package comments

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// three makes a book with three open comments on src.
func three(t *testing.T) (*Book, *MemJournal, []ID) {
	t.Helper()
	b, j, _ := open1(t, src)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	var ids []ID
	for _, q := range []string{"package", "\"hello\"", "\"world\""} {
		at := strings.Index(src, q)
		ids = append(ids, must(b.Add("main.go", sel(buf, at, at+len(q)), "about "+q, Human))(t).ID)
	}
	return b, j, ids
}

func deliver(t *testing.T, b *Book, id BatchID, states ...DeliveryState) {
	t.Helper()
	for _, s := range states {
		ok(t, b.SetDelivery(id, DeliveryUpdate{State: s}))
	}
}

func state(b *Book, id ID) State { v, _ := b.Get(id); return v.State }

func TestSealAndOutcomes(t *testing.T) {
	b, _, ids := three(t)
	ok(t, b.SetExcluded(ids[2], true))
	bt := must(b.Seal(SealOptions{Note: "n"}))(t)
	if len(bt.Items) != 2 || bt.Items[0].Comment != ids[0] || bt.Items[1].Comment != ids[1] || bt.Delivery != Sealed || bt.Seq != 1 {
		t.Fatalf("batch: %+v", bt)
	}
	if state(b, ids[0]) != Sent || state(b, ids[1]) != Sent || state(b, ids[2]) != Open {
		t.Fatal("states after seal")
	}
	if _, err := b.Seal(SealOptions{}); !errors.Is(err, ErrEmptyBatch) {
		t.Fatalf("second seal: %v", err)
	}
	// No outcome before an agent has the batch.
	if err := b.ReportOutcome(bt.ID, ids[0], Edited, ""); !errors.Is(err, ErrStale) {
		t.Fatalf("outcome while sealed: %v", err)
	}
	deliver(t, b, bt.ID, Held, Sending, Delivered)
	ok(t, b.ReportOutcome(bt.ID, ids[0], Replied, "because\nof  this"))
	if err := b.ReportOutcome(bt.ID, ids[0], Declined, "no"); !errors.Is(err, ErrOutcomeSet) {
		t.Fatalf("second outcome: %v", err)
	}
	if err := b.ReportOutcome(bt.ID, ids[2], Edited, ""); !errors.Is(err, ErrNotInBatch) {
		t.Fatalf("outcome for a comment outside the batch: %v", err)
	}
	if err := b.ReportOutcome(bt.ID, ids[1], OutcomeNone, ""); !errors.Is(err, ErrBadOutcome) {
		t.Fatalf("empty outcome: %v", err)
	}
	v, _ := b.Get(ids[0])
	if v.Outcome != Replied || len(v.Notes) != 1 || v.Notes[0].Text != "because of this" || v.Notes[0].Author != Agent || v.State != Sent {
		t.Fatalf("after outcome: %+v", v)
	}
	deliver(t, b, bt.ID, Done)
	// A late answer is still taken while the comment waits on this batch.
	ok(t, b.ReportOutcome(bt.ID, ids[1], Edited, ""))
	// Nothing resolved a comment but the human.
	if state(b, ids[0]) != Sent || state(b, ids[1]) != Sent {
		t.Fatal("an outcome or Done changed the state")
	}
	ok(t, b.Resolve(ids[0]))
	// The human disagrees with the other one: follow up, which reopens it.
	ok(t, b.FollowUp(ids[1], "not what I meant"))
	if v, _ := b.Get(ids[1]); v.State != Open || v.Outcome != OutcomeNone || len(v.Notes) != 1 {
		t.Fatalf("after follow-up: %+v", v)
	}
	// An answer for the old batch no longer applies to it.
	bt2 := must(b.Seal(SealOptions{}))(t)
	if len(bt2.Items) != 1 || bt2.Items[0].Comment != ids[1] || len(bt2.Items[0].Notes) != 1 || bt2.Seq != 2 {
		t.Fatalf("second batch: %+v", bt2)
	}
	if err := b.ReportOutcome(bt.ID, ids[1], Declined, ""); !errors.Is(err, ErrStale) {
		t.Fatalf("answer to the old batch: %v", err)
	}
	if err := b.EditBody(ids[1], "x"); !errors.Is(err, ErrState) {
		t.Fatalf("edit of a sent comment: %v", err)
	}
	ok(t, b.Delete(ids[1]))
	deliver(t, b, bt2.ID, Held, Sending, Delivered)
	if err := b.ReportOutcome(bt2.ID, ids[1], Edited, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("answer for a deleted comment: %v", err)
	}
	checkReplay(t, b)
}

func TestDeliveryTable(t *testing.T) {
	all := []DeliveryState{Sealed, Held, Sending, Queued, Delivered, Uncertain, Done, Failed, Rejected, Withdrawn}
	paths := map[DeliveryState][]DeliveryState{
		Sealed: {}, Held: {Held}, Sending: {Held, Sending}, Queued: {Held, Sending, Queued},
		Delivered: {Held, Sending, Delivered}, Uncertain: {Held, Sending, Uncertain},
		Done: {Held, Sending, Delivered, Done}, Failed: {Held, Sending, Delivered, Failed},
		Rejected: {Held, Sending, Rejected}, Withdrawn: {Held, Withdrawn},
	}
	for _, from := range all {
		for _, to := range all {
			b, _, ids := three(t)
			bt := must(b.Seal(SealOptions{}))(t)
			deliver(t, b, bt.ID, paths[from]...)
			err := b.SetDelivery(bt.ID, DeliveryUpdate{State: to, Detail: "d"})
			allowed := false
			for _, s := range transitions[from] {
				allowed = allowed || s == to
			}
			switch {
			case from.Final() && !errors.Is(err, ErrBatchClosed):
				t.Errorf("%s -> %s: %v, want ErrBatchClosed", from, to, err)
			case !from.Final() && allowed && err != nil:
				t.Errorf("%s -> %s: %v", from, to, err)
			case !from.Final() && !allowed && !errors.Is(err, ErrTransition):
				t.Errorf("%s -> %s: %v, want ErrTransition", from, to, err)
			}
			got, _ := b.Batch(bt.ID)
			want := from
			if err == nil {
				want = to
			}
			if got.Delivery != want {
				t.Errorf("%s -> %s: batch is %s", from, to, got.Delivery)
			}
			// Comments come back exactly when the batch will not be acted on.
			back := got.Delivery == Failed || got.Delivery == Rejected || got.Delivery == Withdrawn
			if s := state(b, ids[0]); (s == Open) != back {
				t.Errorf("%s -> %s: comment is %s", from, to, s)
			}
			if got.Delivery != Sending { // a replay turns Sending into Uncertain
				checkReplay(t, b)
			}
		}
	}
}

func TestFailedKeepsAnsweredComments(t *testing.T) {
	b, _, ids := three(t)
	bt := must(b.Seal(SealOptions{}))(t)
	deliver(t, b, bt.ID, Held, Sending, Delivered)
	ok(t, b.ReportOutcome(bt.ID, ids[0], Edited, ""))
	deliver(t, b, bt.ID, Failed)
	if state(b, ids[0]) != Sent || state(b, ids[1]) != Open || state(b, ids[2]) != Open {
		t.Fatalf("after failure: %s %s %s", state(b, ids[0]), state(b, ids[1]), state(b, ids[2]))
	}
}

func TestRetryIsTheOnlyWayBack(t *testing.T) {
	b, _, _ := three(t)
	bt := must(b.Seal(SealOptions{}))(t)
	if err := b.RetryDelivery(bt.ID); !errors.Is(err, ErrTransition) {
		t.Fatalf("retry of a sealed batch: %v", err)
	}
	deliver(t, b, bt.ID, Held, Sending, Uncertain)
	for _, s := range []DeliveryState{Held, Sending, Delivered, Queued} {
		if err := b.SetDelivery(bt.ID, DeliveryUpdate{State: s}); !errors.Is(err, ErrTransition) {
			t.Fatalf("uncertain -> %s: %v", s, err)
		}
	}
	ok(t, b.RetryDelivery(bt.ID))
	if got, _ := b.Batch(bt.ID); got.Delivery != Held {
		t.Fatalf("after retry: %s", got.Delivery)
	}
	checkReplay(t, b)
}

func TestInterruptedSendIsUncertainAfterRestart(t *testing.T) {
	b, j, ids := three(t)
	bt := must(b.Seal(SealOptions{}))(t)
	deliver(t, b, bt.ID, Held, Sending)
	b2 := must(OpenBook(copyJournal(t, j), testOptions()))(t)
	got, _ := b2.Batch(bt.ID)
	if got.Delivery != Uncertain || len(b2.Report().Interrupted) != 1 {
		t.Fatalf("after restart: %s, %+v", got.Delivery, b2.Report())
	}
	if state(b2, ids[0]) != Sent {
		t.Fatal("comment of an uncertain batch went back to open by itself")
	}
	checkReplay(t, b2)
}

func TestSealedItemsAreSnapshots(t *testing.T) {
	b, _, _ := open1(t, src)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	at := strings.Index(src, "\"hello\"")
	v := must(b.Add("main.go", sel(buf, at, at+7), "c", Human))(t)
	edit(t, buf, at+1, at+6, "HELLO")
	bt := must(b.Seal(SealOptions{}))(t)
	it := bt.Items[0]
	if it.Status != Changed || it.NowText != "\"HELLO\"" || it.Anchor.Quote != "\"hello\"" || it.Now != (Lines{4, 4}) {
		t.Fatalf("item: %+v", it)
	}
	edit(t, buf, 0, 0, "\n\n")
	ok(t, b.Reopen(v.ID))
	ok(t, b.EditBody(v.ID, "changed my mind"))
	if got, _ := b.Batch(bt.ID); got.Items[0].Body != "c" || got.Items[0].Now != (Lines{4, 4}) {
		t.Fatalf("sealed item changed: %+v", got.Items[0])
	}
}

func TestJournalFailureChangesNothing(t *testing.T) {
	b, j, ids := three(t)
	bt := must(b.Seal(SealOptions{}))(t)
	before, n := dump(b), j.Len()
	boom := errors.New("disk full")
	j.FailAppend = func([]byte) error { return boom }
	buf := newBuf("x")
	if _, err := b.Attach("other", buf); err != nil {
		t.Fatal(err)
	}
	checks := map[string]error{
		"add":      func() error { _, err := b.Add("other", sel(buf, 0, 1), "c", Human); return err }(),
		"resolve":  b.Resolve(ids[0]),
		"delete":   b.Delete(ids[1]),
		"follow":   b.FollowUp(ids[2], "x"),
		"delivery": b.SetDelivery(bt.ID, DeliveryUpdate{State: Held}),
		"rename":   b.Rename("main.go", "m.go"),
		"compact":  b.Compact(),
	}
	for name, err := range checks {
		if !errors.Is(err, boom) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if dump(b) != before || j.Len() != n {
		t.Fatal("a failed append changed the book or the journal")
	}
	if n := buf.Snapshot().Markers().Len(); n != 0 {
		t.Fatalf("failed Add left %d markers", n)
	}
	j.FailAppend = nil
	checkReplay(t, b)
}

func TestFileJournal(t *testing.T) {
	dir := t.TempDir()
	name := must(PerUser{Dir: dir}.Sidecar("/some/work space"))(t)
	if !strings.HasPrefix(name, dir) || !strings.HasSuffix(name, "-work_space/comments.jsonl") {
		t.Fatalf("sidecar path %q", name)
	}
	if in := must(InWorkspace{}.Sidecar("/w"))(t); in != filepath.FromSlash("/w/.kaagaz/comments.jsonl") {
		t.Fatalf("in-workspace path %q", in)
	}
	j := must(OpenFileJournal(name, FileOptions{}))(t)
	if _, err := OpenFileJournal(name, FileOptions{}); !errors.Is(err, ErrLocked) {
		t.Fatalf("second open: %v", err)
	}
	b := must(OpenBook(j, testOptions()))(t)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	v := must(b.Add("main.go", sel(buf, 0, 7), "first", Human))(t)
	must(b.Add("main.go", sel(buf, 8, 12), "second", Human))(t)
	want := dump(b)
	ok(t, b.Close())

	// A crash in the middle of an append: an unterminated tail.
	f := must(os.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0))(t)
	must(f.WriteString(`{"v":1,"ev":"deleted","id":"` + string(v.ID) + `"`))(t)
	ok(t, f.Close())
	size := must(os.Stat(name))(t).Size()

	j = must(OpenFileJournal(name, FileOptions{}))(t)
	b = must(OpenBook(j, testOptions()))(t)
	rep := b.Report()
	if rep.TornBytes == 0 || rep.Records != 2 || len(rep.Skipped) != 0 {
		t.Fatalf("report: %+v", rep)
	}
	if dump(b) != want {
		t.Fatal("torn tail changed the book")
	}
	if now := must(os.Stat(name))(t).Size(); now != size-int64(rep.TornBytes) {
		t.Fatalf("file is %d bytes, want %d", now, size-int64(rep.TornBytes))
	}
	// The next append lands on a clean line.
	ok(t, b.Resolve(v.ID))
	want = dump(b)
	ok(t, b.Close())

	// A terminated line that is not a record, and one for an unknown comment.
	f = must(os.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0))(t)
	must(f.WriteString("\x00\x00garbage\n" + `{"v":1,"ev":"resolved","id":"c_nope"}` + "\n" + `{"v":9,"ev":"resolved","id":"` + string(v.ID) + `"}` + "\n"))(t)
	ok(t, f.Close())
	raw := must(os.ReadFile(name))(t)
	j = must(OpenFileJournal(name, FileOptions{}))(t)
	b = must(OpenBook(j, testOptions()))(t)
	if rep := b.Report(); len(rep.Skipped) != 3 || rep.Skipped[0].Index != 3 {
		t.Fatalf("report: %+v", rep)
	}
	if dump(b) != want {
		t.Fatal("skipped records changed the book")
	}
	if err := b.Compact(); !errors.Is(err, ErrSkipped) {
		t.Fatalf("compact over skipped records: %v", err)
	}
	if now := must(os.ReadFile(name))(t); string(now) != string(raw) {
		t.Fatal("the journal was rewritten")
	}
	ok(t, b.Close())
}

func TestCompact(t *testing.T) {
	name := filepath.Join(t.TempDir(), "c.jsonl")
	j := must(OpenFileJournal(name, FileOptions{NoSync: true}))(t)
	b := must(OpenBook(j, testOptions()))(t)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	var ids []ID
	for i := range 5 {
		ids = append(ids, must(b.Add("main.go", sel(buf, i, i+3), "c", Human))(t).ID)
	}
	bt := must(b.Seal(SealOptions{}))(t)
	deliver(t, b, bt.ID, Held, Sending, Delivered)
	ok(t, b.ReportOutcome(bt.ID, ids[0], Declined, "no"))
	ok(t, b.Delete(ids[4]))
	for range 20 {
		edit(t, buf, 0, 0, "x")
		ok(t, b.Checkpoint("main.go", nil))
	}
	want := dump(b)
	before := must(os.Stat(name))(t).Size()
	ok(t, b.Compact())
	if after := must(os.Stat(name))(t).Size(); after >= before {
		t.Fatalf("compaction grew the file: %d -> %d", before, after)
	}
	ok(t, b.Resolve(ids[1])) // appends still work after the rewrite
	ok(t, b.Reopen(ids[1]))
	want = dump(b)
	ok(t, b.Close())
	b = must(OpenBook(must(OpenFileJournal(name, FileOptions{}))(t), testOptions()))(t)
	defer b.Close()
	if got := dump(b); got != want {
		t.Fatalf("after compaction and reload:\n%s\nwant:\n%s", got, want)
	}
	if rep := b.Report(); len(rep.Skipped) != 0 {
		t.Fatalf("report: %+v", rep)
	}
}

func TestRename(t *testing.T) {
	b, _, ids := three(t)
	ok(t, b.Rename("main.go", "cmd/main.go"))
	v, _ := b.Get(ids[0])
	if v.Path != "cmd/main.go" || v.Status != Current {
		t.Fatalf("after rename: %+v", v)
	}
	if got := b.List("cmd/main.go"); len(got) != 3 {
		t.Fatalf("list: %d", len(got))
	}
	checkReplay(t, b)
}
