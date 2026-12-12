package ui

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZGutLCR2UTF16RemovedLinesMatchDiff: chgDiffGit takes the old non-CRLines
// path for non-UTF-8 buffers (snap.Format().Encoding != buffer.UTF8), so
// baseLines are 0-based line indices in bytetext.New(c.base). However,
// chgState.baseLineStrings unconditionally calls changeset.CRLines(c.base),
// splitting any 0x0D 0x0A byte pair (from raw 0x0D 0x0D 0x0A) into an extra
// empty line and shifting every subsequent removed line by +1.
func TestZZGutLCR2UTF16RemovedLinesMatchDiff(t *testing.T) {
	encodeUTF16LE := func(s string) []byte {
		out := []byte{0xFF, 0xFE}
		for _, u := range utf16.Encode([]rune(s)) {
			out = append(out, byte(u), byte(u>>8))
		}
		return out
	}

	t.Run("utf16le_0d0d0a_delete_line_shows_wrong_removed_line", func(t *testing.T) {
		pad := strings.Repeat("丁", 4100) // >8000 non-NUL bytes so '\n' past byte 8000 stays non-binary
		rawBase := encodeUTF16LE("\u0d4e\u0a0d" + pad + "\nalpha\nbeta\ngamma\n")
		rawNow := encodeUTF16LE("\u0d4e\u0a0d" + pad + "\nalpha\ngamma\n")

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
		_, baseLines, ok := chgDiffSnap(context.Background(), bt, snap)
		if !ok || len(baseLines) != 1 {
			t.Fatalf("ok=%v baseLines=%v, want 1 removed hunk", ok, baseLines)
		}
		st := chgState{base: bt}
		got := st.baseLineStrings(baseRange{start: baseLines[0][0], end: baseLines[0][1]})
		want := []string{"\x00b\x00e\x00t\x00a\x00"}
		if !slices.Equal(got, want) {
			t.Errorf("baseLineStrings(%v) = %q, want %q (CRLines shifted UTF-16 base lines by +1)", baseLines[0], got, want)
		}
	})

	t.Run("utf8_r_rn_base_against_utf16_drops_last_removed_line", func(t *testing.T) {
		pad := strings.Repeat("丁", 4100)
		rawBase := []byte("a\r\r\nb\nc\nd\n")
		rawNow := encodeUTF16LE(pad + "\nnew\n")

		bt, none := chgText(rawBase)
		if none {
			t.Fatal("premise: base is text")
		}
		b, err := buffer.Open(bytes.NewReader(rawNow), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		snap := b.Snapshot()
		if snap.Format().Encoding != buffer.UTF16LE || isBinarySnap(snap) {
			t.Fatalf("premise: non-binary UTF-16LE buffer (enc=%v bin=%v)", snap.Format().Encoding, isBinarySnap(snap))
		}
		_, baseLines, ok := chgDiffSnap(context.Background(), bt, snap)
		if !ok || len(baseLines) == 0 {
			t.Fatalf("ok=%v baseLines=%v, want removed hunk covering base", ok, baseLines)
		}
		st := chgState{base: bt}
		var all []string
		for _, bl := range baseLines {
			all = append(all, st.baseLineStrings(baseRange{start: bl[0], end: bl[1]})...)
		}
		if len(all) == 0 || all[len(all)-1] != "d" {
			t.Errorf("removed lines = %q, want last line \"d\" (CRLines extra line pushed \"d\" past baseLines end %v)", all, baseLines)
		}
	})
}
