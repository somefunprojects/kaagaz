package view

// Review 1 of Document.MergeDisk (view/external.go, ruling R19). Each test
// states the promise it breaks and the one-line reproduction. Scripted
// store only: no file is touched.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func r1mOpen(t *testing.T, store filestore.Store) *Document {
	t.Helper()
	d, err := OpenDocument(context.Background(), store, "f", buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// r1mType is the human typing text at byte offset at.
func r1mType(t *testing.T, d *Document, at int, text string) buffer.Rev {
	t.Helper()
	cur := d.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: at, End: at, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew})
	if err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("typing: %v %v", err, res.Conflicts)
	}
	return res.Rev
}

// r1mPoll is what ui.Workspace.poll does for a tab, until nothing moves.
func r1mPoll(d *Document) {
	for range 8 {
		d.CheckDisk()
		if st, _ := d.Status(); st == SaveDiskChanged && d.CanMergeDisk() {
			d.MergeDisk(Agent)
			d.WaitSave()
			continue
		}
		return
	}
}

func r1mText(d *Document) string { return d.Buf.Snapshot().Text().String() }

// PROMISE BROKEN: Modified "reports whether the text differs from what was
// loaded or last saved" (document.go), i.e. from the file. After a merge
// beside unsaved typing, savedRev still names the text from BEFORE the
// agent's write while seen names the agent's file; undoing back to the old
// text reports "not modified" although the file holds the agent's edit.
// The user rejected the agent's edit, the strip says there is nothing to
// save, and the rejected edit is what stays in the file.
// REPRO: type; agent writes elsewhere (merged); undo typing; undo agent turn.
func TestZZReview1MergeRejectedAgentEditStaysOnDiskUnmodified(t *testing.T) {
	s := &scriptStore{data: []byte("one\ntwo\nthree\nfour\nfive\n")}
	d := r1mOpen(t, s)
	r1mType(t, d, 0, "mine ")
	s.set("one\ntwo\nthree\nfour\nFIVE by agent\n")
	r1mPoll(d)
	if got := r1mText(d); got != "mine one\ntwo\nthree\nfour\nFIVE by agent\n" {
		t.Fatalf("setup: the far change did not come in: %q (%s)", got, d.MergeNote())
	}
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatalf("undo typing: %v", err)
	}
	if _, err := d.Hist.Undo(Agent); err != nil {
		t.Fatalf("undo agent turn: %v", err)
	}
	if got := r1mText(d); got != "one\ntwo\nthree\nfour\nfive\n" {
		t.Fatalf("setup: after both undos: %q", got)
	}
	r1mPoll(d)
	disk := string(s.data)
	if r1mText(d) != disk && !d.Modified() {
		st, why := d.Status()
		t.Fatalf("buffer %q, file %q, yet Modified() is false (state %d %q): the rejected agent edit stays in the file and nothing says there is something to save",
			r1mText(d), disk, st, why)
	}
}

// PROMISE BROKEN: R19 "refuses on contact with unsaved typing ... never a
// silent merge"; external.go: "Nothing is merged inside a line" and, at the
// Apply, "the user typed there in this very moment: the next call compares
// again". The line rule is checked on a snapshot taken BEFORE merge3 runs;
// a keystroke that lands while merge3 computes is rebased by Buffer.Apply,
// whose conflict rule is byte overlap, so the agent's edit and the
// keystroke are joined inside one line with no conflict shown.
// REPRO: agent rewrites the end of a line of a large file; type at the
// start of that line while MergeDisk is computing.
func TestZZReview1MergeKeystrokeDuringMergeIsJoinedInsideTheLine(t *testing.T) {
	const n = 2000 // n*n == merge3.maxCells: the slowest line comparison
	var b, th strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d of the file\n", i)
		switch i {
		case 0, n - 1:
			fmt.Fprintf(&th, "line %d of the file, changed by the agent\n", i)
		default:
			fmt.Fprintf(&th, "line %d of the file\n", i)
		}
	}
	base, theirs := b.String(), th.String()
	joined := 0
	var example string
	for trial := range 60 {
		rs := &r1mReadSignal{scriptStore: &scriptStore{data: []byte(base)}}
		d := r1mOpen(t, rs)
		rs.set(theirs)
		d.CheckDisk()
		if !d.CanMergeDisk() {
			t.Fatalf("setup: nothing to merge")
		}
		read := rs.arm()
		var humanRev buffer.Rev
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-read
			time.Sleep(time.Duration(trial) * 500 * time.Microsecond)
			humanRev = r1mType(t, d, 0, "MINE ")
		}()
		d.MergeDisk(Agent)
		d.WaitSave()
		wg.Wait()
		snap := d.Buf.Snapshot()
		first, _, _ := strings.Cut(snap.Text().String(), "\n")
		// the agent's entry, if it was applied
		var agentRev buffer.Rev
		for r := snap.Rev(); r > 0; r-- {
			if e, ok := snap.Entry(r); ok && e.Actor == Agent {
				agentRev = r
			}
		}
		if agentRev > humanRev && strings.HasPrefix(first, "MINE ") && strings.HasSuffix(first, "changed by the agent") {
			joined++
			example = fmt.Sprintf("trial %d (keystroke %v after the read): line 1 is %q, conflict shown: %v, note %q",
				trial, time.Duration(trial)*500*time.Microsecond, first, d.DiskConflict(), d.MergeNote())
		}
		d.Close()
	}
	if joined > 0 {
		t.Fatalf("%d of 60 keystrokes typed before the agent's edit was applied were merged with it inside one line, silently. %s", joined, example)
	}
}

// r1mReadSignal closes read when the next Read returns.
type r1mReadSignal struct {
	*scriptStore
	mu   sync.Mutex
	read chan struct{}
}

func (r *r1mReadSignal) arm() chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.read = make(chan struct{})
	return r.read
}

func (r *r1mReadSignal) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	data, id, err := r.scriptStore.Read(ctx, name)
	r.mu.Lock()
	if r.read != nil {
		close(r.read)
		r.read = nil
	}
	r.mu.Unlock()
	return data, id, err
}

// PROMISE BROKEN: an agent's write reaches the buffer "as an edit by the
// Agent actor" (R19) and the file is then what the buffer saves. The merge
// carries text only: when the agent's write changes the file's encoding
// (rewrites a UTF-16 file as UTF-8, or drops a byte order mark, as tools
// do), the buffer keeps the old format, is reported modified although the
// user typed nothing, and the next save rewrites the agent's file in the
// old encoding.
// REPRO: open a UTF-8 file with a BOM; agent rewrites it without BOM and
// changes one line; save.
func TestZZReview1MergeDropsTheAgentsEncodingChange(t *testing.T) {
	s := &scriptStore{data: []byte("\xEF\xBB\xBFone\ntwo\n")}
	d := r1mOpen(t, s)
	agent := "one\nTWO by agent\n"
	s.set(agent)
	r1mPoll(d)
	if r1mText(d) != agent {
		t.Fatalf("setup: not merged: %q (%s)", r1mText(d), d.MergeNote())
	}
	if d.Modified() {
		t.Errorf("the user typed nothing and the buffer shows the agent's text, yet Modified() is true")
	}
	d.Save(false)
	d.WaitSave()
	if got := string(s.data); got != agent {
		t.Errorf("after a save with nothing typed the file is %q, the agent wrote %q: its encoding change was reverted", got, agent)
	}
}

// PROMISE BROKEN: MergeNote and the CONFLICT strip tell the user what
// happened to a change on disk. A writer that truncates and then writes
// (os.WriteFile, every agent tool) is seen half-way by the one-second
// poll: with unsaved typing anywhere that half file "conflicts", CONFLICT
// is announced for a file that never conflicted.
// REPRO: type on line 1; agent rewrites line 5 with truncate-then-write; poll in between.
func TestZZReview1MergePartialWriteIsAnnouncedAsConflict(t *testing.T) {
	s := &scriptStore{data: []byte("one\ntwo\nthree\nfour\nfive\n")}
	d := r1mOpen(t, s)
	r1mType(t, d, 0, "mine ")
	s.set("") // O_TRUNC, seen by the poll
	r1mPoll(d)
	sawConflict, note := d.DiskConflict(), d.MergeNote()
	s.set("one\ntwo\nthree\nfour\nFIVE by agent\n")
	r1mPoll(d)
	if got := r1mText(d); got != "mine one\ntwo\nthree\nfour\nFIVE by agent\n" {
		t.Fatalf("the complete write did not come in: %q (%s)", got, d.MergeNote())
	}
	if sawConflict {
		t.Fatalf("a write that touches nothing the user typed was announced as a conflict while it was half written: %q", note)
	}
}

// PROMISE BROKEN: "Unsaved text elsewhere in the buffer stays as it is"
// and nothing is lost by a merge. A half-written file (truncated, or cut
// in the middle) that does not touch the unsaved typing is merged as the
// agent deleting the rest of the file; a save in that second writes the
// truncated text as the user's own save.
// REPRO: type on line 1; agent's rewrite is seen cut after line 3; cmd-S.
func TestZZReview1MergeHalfWrittenFileDeletesTheTail(t *testing.T) {
	s := &scriptStore{data: []byte("one\ntwo\nthree\nfour\nfive\n")}
	d := r1mOpen(t, s)
	r1mType(t, d, 0, "mine ")
	s.set("one\ntwo\nthree\n") // the writer is half-way
	r1mPoll(d)
	if got := r1mText(d); !strings.Contains(got, "five") {
		d.Save(false)
		d.WaitSave()
		st, _ := d.Status()
		t.Fatalf("a half-written file was merged as a deletion: buffer %q; a save now ends in state %d with the file %q",
			got, st, string(s.data))
	}
}
