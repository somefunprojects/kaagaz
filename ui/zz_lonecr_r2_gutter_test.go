package ui

import (
	"bytes"
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZLoneCRR2GutterMarksBelowLoneCRBeforeCRLF: chgDiffBytes diffs
// changeset.LoneCRLines(base/now) where each lone CR (including the first CR
// of "\r\r\n") starts a new diff line, then indexes h.Target.Start/End
// directly into rope.Rope.LineStart (which breaks lines on '\n' only).
//
// Below "\r\r\n", this regresses editor (where lfOnly collapsed "\r\r\n" to
// one "\r\n" line, matching the rope):
//   - an untouched line below the edit is painted changed;
//   - the edited line itself is left unpainted;
//   - K "\r\r\n" lines above shift the mark by K lines (not just one);
//   - editing or appending the last line collapses to {Len, Len} (a red
//     deletion dot at EOF instead of a green added/modified bar);
//   - a deletion dot sits on the wrong untouched line below.
func TestZZLoneCRR2GutterMarksBelowLoneCRBeforeCRLF(t *testing.T) {
	openSnap := func(t *testing.T, s string) *buffer.Snapshot {
		t.Helper()
		b, err := buffer.Open(bytes.NewReader([]byte(s)), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		return b.Snapshot()
	}

	t.Run("edit_below_r_rn_marks_only_edited_line", func(t *testing.T) {
		base, none := chgText([]byte("a\r\r\nb\nc\n"))
		if none {
			t.Fatal("premise: base is text")
		}
		snap := openSnap(t, "a\r\r\nX\nc\n")
		spans, _, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok || len(spans) != 1 {
			t.Fatalf("ok=%v spans=%v, want 1 changed span", ok, spans)
		}
		// Buffer line 1 is "X\n" at bytes [4, 6); line 2 is untouched "c\n" at [6, 8).
		want := chgRange{from: 4, to: 6}
		if spans[0] != want {
			t.Errorf("span = %+v (text %q), want %+v (edited %q only; must not paint untouched \"c\\n\")",
				spans[0], snap.Text().Slice(spans[0].from, spans[0].to).String(), want, "X\n")
		}
	})

	t.Run("two_r_rn_above_shifts_by_two", func(t *testing.T) {
		base, none := chgText([]byte("a\r\r\nb\r\r\nc\nd\ne\n"))
		if none {
			t.Fatal("premise: base is text")
		}
		snap := openSnap(t, "a\r\r\nb\r\r\nX\nd\ne\n")
		spans, _, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok || len(spans) != 1 {
			t.Fatalf("ok=%v spans=%v, want 1 changed span", ok, spans)
		}
		// Buffer line 2 is "X\n" at bytes [8, 10); untouched "e\n" is at [12, 14).
		want := chgRange{from: 8, to: 10}
		if spans[0] != want {
			t.Errorf("span = %+v (text %q), want %+v (edited %q only)",
				spans[0], snap.Text().Slice(spans[0].from, spans[0].to).String(), want, "X\n")
		}
	})

	t.Run("edit_last_line_below_r_rn_is_not_deletion_dot", func(t *testing.T) {
		base, none := chgText([]byte("a\r\r\nb\n"))
		if none {
			t.Fatal("premise: base is text")
		}
		snap := openSnap(t, "a\r\r\nX\n")
		spans, _, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok || len(spans) != 1 {
			t.Fatalf("ok=%v spans=%v, want 1 changed span", ok, spans)
		}
		want := chgRange{from: 4, to: 6}
		if spans[0] != want {
			t.Errorf("span = %+v (len=%d), want %+v (non-empty mark on \"X\\n\", not EOF deletion dot)",
				spans[0], snap.Text().Len(), want)
		}
	})

	t.Run("append_line_below_r_rn_is_not_deletion_dot", func(t *testing.T) {
		base, none := chgText([]byte("a\r\r\n"))
		if none {
			t.Fatal("premise: base is text")
		}
		snap := openSnap(t, "a\r\r\nX\n")
		spans, _, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok || len(spans) != 1 {
			t.Fatalf("ok=%v spans=%v, want 1 added span", ok, spans)
		}
		want := chgRange{from: 4, to: 6}
		if spans[0] != want {
			t.Errorf("span = %+v (len=%d), want %+v (pure addition must not collapse to EOF deletion dot)",
				spans[0], snap.Text().Len(), want)
		}
	})

	t.Run("delete_below_r_rn_marks_exact_deletion_edge", func(t *testing.T) {
		base, none := chgText([]byte("a\r\r\nb\nc\nd\n"))
		if none {
			t.Fatal("premise: base is text")
		}
		snap := openSnap(t, "a\r\r\nc\nd\n")
		spans, _, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok || len(spans) != 1 {
			t.Fatalf("ok=%v spans=%v, want 1 deletion mark", ok, spans)
		}
		// "b\n" was deleted right before "c\n" (offset 4), not before "d\n" (offset 6).
		want := chgRange{from: 4, to: 4}
		if spans[0] != want {
			t.Errorf("deletion mark = %+v (line %d), want %+v (before \"c\\n\", line 1)",
				spans[0], snap.Text().OffsetToPoint(spans[0].from).Line, want)
		}
	})

	t.Run("edit_after_lone_cr_on_same_line_does_not_mark_untouched_next_line", func(t *testing.T) {
		base, none := chgText([]byte("a\r\r\nc\n"))
		if none {
			t.Fatal("premise: base is text")
		}
		// Buffer line 0 changed ("a\r\r\n" -> "a\rX\r\n", bytes [0, 5)); line 1 ("c\n", [5, 7)) is untouched.
		snap := openSnap(t, "a\rX\r\nc\n")
		spans, _, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok || len(spans) == 0 {
			t.Fatalf("ok=%v spans=%v, want a changed mark", ok, spans)
		}
		text := snap.Text()
		cStart := text.LineStart(1)
		coversLine0 := false
		for _, sp := range spans {
			if sp.from < cStart && sp.to > 0 {
				coversLine0 = true
			}
			if sp.to > cStart {
				t.Errorf("span %+v covers untouched line 1 (\"c\\n\", start=%d)", sp, cStart)
			}
		}
		if !coversLine0 {
			t.Errorf("spans %+v leave changed line 0 (\"a\\rX\\r\\n\") unpainted", spans)
		}
	})
}
