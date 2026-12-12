package ui

import (
	"bytes"
	"context"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

func b6UTF16LE(s string) []byte {
	out := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(s)) {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

func b6Open(t *testing.T, raw []byte) *buffer.Snapshot {
	t.Helper()
	b, err := buffer.Open(bytes.NewReader(raw), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return b.Snapshot()
}

// b6: stepBlameIn runs isBinarySnap on the UI goroutine every frame blame
// is on and rested (ui/blame.go, before needCheck). For a UTF-16 buffer,
// Snapshot.Encode writes through a bufio.Writer whose errors the rune loop
// ignores: once the 8000-byte head is full it still walks every rune of
// the text. So the per-frame cost grows with the file (up to blameMaxBytes)
// where a UTF-8 or read-only buffer stops at 8000 bytes.
func TestZZB6IsBinarySnapUTF16IsFlat(t *testing.T) {
	line := "the quick brown fox jumps\n"
	small := b6Open(t, b6UTF16LE(string(bytes.Repeat([]byte(line), 600))))      // ~16 KB rope
	big := b6Open(t, b6UTF16LE(string(bytes.Repeat([]byte(line), 1900000/26)))) // ~1.9 MB rope (under blameMaxBytes)
	if small.ReadOnly() || big.ReadOnly() || big.Format().Encoding != buffer.UTF16LE {
		t.Fatal("premise: editable UTF-16LE buffers")
	}
	if !isBinarySnap(small) || !isBinarySnap(big) {
		t.Fatal("premise: UTF-16 with ASCII holds a NUL in its first 8000 bytes")
	}
	best := func(s *buffer.Snapshot) time.Duration {
		m := time.Duration(1 << 62)
		for range 7 {
			t0 := time.Now()
			isBinarySnap(s)
			if d := time.Since(t0); d < m {
				m = d
			}
		}
		return m
	}
	ds, db := best(small), best(big)
	if db > 20*ds && db > time.Millisecond {
		t.Errorf("isBinarySnap per frame: %v on a 1.9 MB UTF-16 buffer vs %v on 16 KB (%.0fx); it reads only 8000 bytes, so it should not grow with the file", db, ds, float64(db)/float64(ds))
	}
}

// b6: chgDiffSnap diffs the encoded raw bytes but places the hunks by the
// decoded rope's lines. A one-line UTF-16LE file with no NUL (text under
// git's rule) whose code units hold 0x0A bytes (U+4E0A 上 is 0A 4E) has
// more raw "lines" than rope lines: an edit to its only line gets a
// zero-width mark at the end of the text, not a changed mark on line 1.
func TestZZB6UTF16NoNULEditMarksItsLine(t *testing.T) {
	base := b6UTF16LE("上上")
	now := b6UTF16LE("上下上")
	snap := b6Open(t, now)
	if snap.ReadOnly() || snap.Text().LineCount() != 1 {
		t.Fatalf("premise: editable, one line (ro=%v lines=%d)", snap.ReadOnly(), snap.Text().LineCount())
	}
	bt, none := chgText(base)
	if none || isBinarySnap(snap) {
		t.Fatal("premise: both sides text under git's rule")
	}
	spans, _, ok := chgDiffSnap(context.Background(), bt, snap)
	if !ok || len(spans) == 0 {
		t.Fatalf("ok=%v spans=%v, want a mark", ok, spans)
	}
	for _, r := range spans {
		if r.from == 0 && r.to > 0 {
			return
		}
	}
	t.Errorf("one-line UTF-16LE file edited: spans=%v (text len %d), want a changed range covering line 1", spans, snap.Text().Len())
}
