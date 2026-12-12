package ui

import (
	"bytes"
	"context"
	"testing"
	"unicode/utf16"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// b5: chgDiffSnap diffs an editable buffer's decoded text, but the base
// (chgText) is the file's raw bytes. A UTF-16LE file (BOM) with no NUL in
// its first 8000 raw bytes is text under git's rule; the buffer decodes it
// to UTF-8, so an unchanged file gets a change mark on line 1. The review
// (raw bytes) shows no change. Encoding the snapshot (as the read-only path
// does) would compare like with like.
func TestZZB5UTF16NoNULUnchangedHasNoMarks(t *testing.T) {
	raw := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune("中文字符串")) {
		raw = append(raw, byte(u), byte(u>>8))
	}
	if changeset.IsBinary(raw) {
		t.Fatal("premise: no NUL in the raw bytes")
	}
	b, err := buffer.Open(bytes.NewReader(raw), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	snap := b.Snapshot()
	if snap.ReadOnly() || snap.Text().String() != "中文字符串" {
		t.Fatalf("premise: opens editable as decoded UTF-16 (ro=%v text=%q)", snap.ReadOnly(), snap.Text().String())
	}
	base, none := chgText(raw)
	if none {
		t.Fatal("premise: base is text")
	}
	spans, _, ok := chgDiffSnap(context.Background(), base, snap)
	if !ok || len(spans) != 0 {
		t.Errorf("unchanged UTF-16LE file: ok=%v spans=%v, want ok and no marks", ok, spans)
	}
}
