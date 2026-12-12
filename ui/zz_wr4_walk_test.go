package ui

import (
	"fmt"
	"strings"
	"testing"
)

// Reviewer tests, round 4 (walk-removed-lines, a283e9659). Promise: every
// stop either highlights exactly the lines its status names, or puts the
// caret on the anchor line and the status says so, with no tint. Round 5:
// unsaved edits that touch a new-side stop land on the anchor with
// "(unsaved edits)" and no tint.

// wr4Line is buffer line n (1-based) of path's open buffer, without its
// line break.
func wr4Line(r *orderRig, path string, n int) string {
	t := r.w.tabs[path].doc.Buf.Snapshot().Text()
	if n < 1 || n > t.LineCount() {
		return fmt.Sprintf("<no line %d>", n)
	}
	end := t.Len()
	if n < t.LineCount() {
		end = t.LineStart(n)
	}
	return strings.TrimSuffix(t.Slice(t.LineStart(n-1), end).String(), "\n")
}

// wr4Check: a lit new-side stop tints buffer lines whose text is exactly
// the stop's review lines (want, in order); an unlit one says "at anchor
// line N" with the caret on N and no tint.
func wr4Check(t *testing.T, r *orderRig, msg string, line int, want []string) {
	t.Helper()
	h := r.w.rv.here
	if h == nil {
		if !strings.Contains(msg, fmt.Sprintf("at anchor line %d", line)) {
			t.Fatalf("no tint, caret on %d, status %q does not say it is at that anchor line", line, msg)
		}
		return
	}
	var got []string
	for n := h.from; n <= h.to; n++ {
		got = append(got, wr4Line(r, "f.txt", n))
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("status %q: tint on buffer lines %d-%d reads %q, the stop's lines are %q (caret %d)", msg, h.from, h.to, got, want, line)
	}
	if line < h.from || line > h.to {
		t.Fatalf("status %q: caret on %d, outside the tint %d-%d", msg, line, h.from, h.to)
	}
}

func wr4Rig(t *testing.T) *orderRig {
	now := wrLines(40, nil, nil)
	for _, n := range []int{5, 6, 7} {
		now = strings.Replace(now, fmt.Sprintf("line %d\n", n), fmt.Sprintf("changed %d\n", n), 1)
	}
	r := wrRig(t, wrLines(40, nil, nil), now)
	r.s.until("f.txt loaded", func() bool { return r.w.tabs["f.txt"] != nil })
	return r
}

// (Q1) Unsaved edits at the edges of a new-side stop f.txt:5-7 (lines
// "changed 5".."changed 7"): whatever lands, the tint is on exactly the
// stop's lines, or there is none and the caret is on the named anchor.
func TestZZWR4UnsavedEditAtStopEdges(t *testing.T) {
	want := []string{"changed 5", "changed 6", "changed 7"}
	for _, c := range []struct {
		name string
		edit func(t *testing.T, r *orderRig)
	}{
		{"line put in at the start of line 5", func(t *testing.T, r *orderRig) {
			b := r.w.tabs["f.txt"].doc.Buf
			agentInsert(t, b, b.Snapshot().Text().LineStart(4), "unsaved\n")
		}},
		{"text put at the end of line 4", func(t *testing.T, r *orderRig) {
			b := r.w.tabs["f.txt"].doc.Buf
			agentInsert(t, b, b.Snapshot().Text().LineStart(4)-1, " typed")
		}},
		{"line break of line 4 deleted (joins 4 and 5)", func(t *testing.T, r *orderRig) {
			b := r.w.tabs["f.txt"].doc.Buf
			s := b.Snapshot().Text().LineStart(4)
			agentDelete(t, b, s-1, s)
		}},
		{"line put in at the start of line 8", func(t *testing.T, r *orderRig) {
			b := r.w.tabs["f.txt"].doc.Buf
			agentInsert(t, b, b.Snapshot().Text().LineStart(7), "unsaved\n")
		}},
		{"line break of line 7 deleted (joins 7 and 8)", func(t *testing.T, r *orderRig) {
			b := r.w.tabs["f.txt"].doc.Buf
			s := b.Snapshot().Text().LineStart(7)
			agentDelete(t, b, s-1, s)
		}},
		{"lines 4-8 deleted", func(t *testing.T, r *orderRig) {
			b := r.w.tabs["f.txt"].doc.Buf
			tx := b.Snapshot().Text()
			agentDelete(t, b, tx.LineStart(3), tx.LineStart(8))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := wr4Rig(t)
			c.edit(t, r)
			r.frames()
			if _, err := r.order("f.txt:5-7\n"); err != nil {
				t.Fatal(err)
			}
			msg, line := r.step(CmdCallNext)
			wr4Check(t, r, msg, line, want)
		})
	}
}

// (Q1) An edit inside the stop typed and taken back out: the buffer is the
// saved file again. If the document says it has no unsaved changes, the
// stop must not say "(unsaved edits)".
func TestZZWR4RevertedEditSaysUnsaved(t *testing.T) {
	r := wr4Rig(t)
	d := r.w.tabs["f.txt"].doc
	at := d.Buf.Snapshot().Text().LineStart(5) + 2
	agentInsert(t, d.Buf, at, "x")
	agentDelete(t, d.Buf, at, at+1)
	r.frames()
	if _, err := r.order("f.txt:5-7\n"); err != nil {
		t.Fatal(err)
	}
	msg, _ := r.step(CmdCallNext)
	if !d.Modified() && strings.Contains(msg, "unsaved edits") {
		t.Fatalf("buffer is the saved file (not modified), status %q says unsaved edits", msg)
	}
}

// (Q1) A stop whose ends are unchanged lines between two changed ones
// (changes at 4 and 9; stops f.txt:5-9 and f.txt:4-8): the review maps an
// end that sits in a gap from the nearest changed part, taking the lines
// between as unedited. A line put in between that part and the stop's end,
// outside the stop's lines, is not "touching" by unsavedTouchesRange, yet
// it moves the mapped end onto the unsaved line.
func TestZZWR4UnsavedLineBetweenPartAndStopEnd(t *testing.T) {
	for _, c := range []struct {
		name, stop string
		want       []string
		edit       func(t *testing.T, r *orderRig)
	}{
		{"Enter and a line at the end of line 4, stop 5-9", "f.txt:5-9\n",
			[]string{"line 5", "line 6", "line 7", "line 8", "changed 9"},
			func(t *testing.T, r *orderRig) {
				b := r.w.tabs["f.txt"].doc.Buf
				agentInsert(t, b, b.Snapshot().Text().LineStart(4)-1, "\nunsaved")
			}},
		{"a line put in at the start of line 9, stop 4-8", "f.txt:4-8\n",
			[]string{"changed 4", "line 5", "line 6", "line 7", "line 8"},
			func(t *testing.T, r *orderRig) {
				b := r.w.tabs["f.txt"].doc.Buf
				agentInsert(t, b, b.Snapshot().Text().LineStart(8), "unsaved\n")
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := wrLines(40, nil, nil)
			for _, n := range []int{4, 9} {
				now = strings.Replace(now, fmt.Sprintf("line %d\n", n), fmt.Sprintf("changed %d\n", n), 1)
			}
			r := wrRig(t, wrLines(40, nil, nil), now)
			r.s.until("f.txt loaded", func() bool { return r.w.tabs["f.txt"] != nil })
			c.edit(t, r)
			r.frames()
			if _, err := r.order(c.stop); err != nil {
				t.Fatal(err)
			}
			msg, line := r.step(CmdCallNext)
			if strings.Contains(msg, "context") {
				t.Fatalf("premise: %q is a context stop", msg)
			}
			wr4Check(t, r, msg, line, c.want)
		})
	}
}
