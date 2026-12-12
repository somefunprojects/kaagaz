package view

// The fixer's own tests for review 1 of MergeDisk (DECISIONS 27). Scripted
// store only.

import (
	"bytes"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// A content that looks cut short is brought in once it has stayed on disk
// for settleCut: a real deletion of the last lines is late, not lost.
func TestMergeCutShortComesInAfterSettle(t *testing.T) {
	old := settleCut
	settleCut = 100 * time.Millisecond
	defer func() { settleCut = old }()
	s := &scriptStore{data: []byte("one\ntwo\nthree\nfour\nfive\n")}
	d := r1mOpen(t, s)
	r1mType(t, d, 0, "mine ")
	s.set("one\ntwo\nthree\n")
	r1mPoll(d)
	if got := r1mText(d); got != "mine one\ntwo\nthree\nfour\nfive\n" || d.DiskConflict() {
		t.Fatalf("brought in at once: %q conflict %v", got, d.DiskConflict())
	}
	if d.CanMergeDisk() {
		t.Fatalf("offered before settleCut")
	}
	time.Sleep(150 * time.Millisecond)
	r1mPoll(d)
	if got := r1mText(d); got != "mine one\ntwo\nthree\n" {
		t.Fatalf("after settleCut: %q (%s)", got, d.MergeNote())
	}
	if !d.Modified() {
		t.Fatalf("the typing is not saved, yet not modified")
	}
}

// A UTF-16 file that the agent rewrites as UTF-8 is saved as UTF-8; the
// encoder writes UTF-16 the way the buffer does.
func TestMergeTakesTheAgentsEncoding(t *testing.T) {
	utf16le := func(s string) string {
		out := []byte{0xFF, 0xFE} // BMP only: enough here
		for _, r := range s {
			out = append(out, byte(r), byte(r>>8))
		}
		return string(out)
	}
	s := &scriptStore{data: []byte(utf16le("one\ntwo\n"))}
	d := r1mOpen(t, s)
	s.set("one\nTWO\n")
	r1mPoll(d)
	if r1mText(d) != "one\nTWO\n" || d.Modified() {
		t.Fatalf("not merged cleanly: %q modified %v", r1mText(d), d.Modified())
	}
	r1mType(t, d, 0, "é ")
	d.Save(false)
	d.WaitSave()
	if got := string(s.data); got != "é one\nTWO\n" {
		t.Fatalf("saved %q", got)
	}
	// and back: the encoder's UTF-16 is the buffer's
	snap := d.Buf.Snapshot()
	var mine, theirs bytes.Buffer
	if err := encodeAs(&mine, snap, buffer.Format{Encoding: buffer.UTF16LE, BOM: true}); err != nil {
		t.Fatal(err)
	}
	ref, err := buffer.Open(bytes.NewReader([]byte(utf16le(snap.Text().String()))), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ref.Snapshot().Encode(&theirs)
	if !bytes.Equal(mine.Bytes(), theirs.Bytes()) {
		t.Fatalf("UTF-16 encodings differ: %x vs %x", mine.Bytes(), theirs.Bytes())
	}
}

// The reviewer's keystroke race again, without the settle wait in front of
// the merge, so that keystrokes land while merge3 computes and the exact
// revision check (applyExact) is what is tested.
func TestMergeKeystrokeRaceWithoutSettle(t *testing.T) {
	old := settleRead
	settleRead = 0
	defer func() { settleRead = old }()
	TestZZReview1MergeKeystrokeDuringMergeIsJoinedInsideTheLine(t)
}
