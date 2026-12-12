package ui

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZGutLCRUTF16NoNULDoesNotCollapseEditToEOFDot: in a non-NUL UTF-16LE
// file (text under git's rule, zero lone CRs in the decoded UTF-8 text) whose
// encoded bytes contain 0x0D 0x0D 0x0A (U+0D4E U+0A0D) above LF lines,
// chgDiffBytes calls changeset.CRLines on the raw UTF-16 bytes, splitting the
// sequence into an extra diff line that loneCRs(snap.Text()) cannot cancel.
// That adds an extra +1 line shift beyond base 974aaf8d6 and collapses a
// non-empty line edit into a zero-width EOF deletion dot {Len, Len}.
func TestZZGutLCRUTF16NoNULDoesNotCollapseEditToEOFDot(t *testing.T) {
	encodeUTF16LE := func(s string) []byte {
		out := []byte{0xFF, 0xFE}
		for _, u := range utf16.Encode([]rune(s)) {
			out = append(out, byte(u), byte(u>>8))
		}
		return out
	}
	pad := strings.Repeat("丁", 4100) // >8000 non-NUL bytes so '\n' past byte 8000 stays non-binary
	rawBase := encodeUTF16LE("\u0d4e\u0a0d" + pad + "\na\nb\n")
	rawNow := encodeUTF16LE("\u0d4e\u0a0d" + pad + "\nA\nb\n")

	bt, none := chgText(rawBase)
	if none {
		t.Fatal("premise: base is text under git's rule")
	}
	b, err := buffer.Open(bytes.NewReader(rawNow), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	snap := b.Snapshot()
	if snap.ReadOnly() || snap.Format().Encoding != buffer.UTF16LE || isBinarySnap(snap) {
		t.Fatalf("premise: editable non-binary UTF-16LE buffer (ro=%v enc=%v bin=%v)", snap.ReadOnly(), snap.Format().Encoding, isBinarySnap(snap))
	}
	spans, _, ok := chgDiffSnap(context.Background(), bt, snap)
	if !ok || len(spans) != 1 {
		t.Fatalf("ok=%v spans=%v, want 1 span", ok, spans)
	}
	if spans[0].to <= spans[0].from {
		t.Errorf("non-empty edit in UTF-16LE file with zero lone CRs collapsed to zero-width dot %+v (text len %d)", spans[0], snap.Text().Len())
	}
}
