package ui

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Lone CRs in a file tab's gutter: the diff reads a lone CR as the end of
// a line (as the review does, also one right before a CR LF), and its
// hunks land on the buffer's text by offset, so a mark can start or end
// part way along a line; blame still counts git's lines (LF alone).
func TestLoneCRGutterCases(t *testing.T) {
	for _, c := range []struct {
		base, now string
		spans     []chgRange
		rows      [][]string // removed rows per hunk
		heads     []int      // per buffer line (the last, empty one too): its base line as git counts, -1 changed
	}{
		{"a\nb\r", "a\nc\r", []chgRange{{2, 4}}, [][]string{{"b"}}, []int{0, -1}},                                       // lone CR at the end
		{"\rx\ny\n", "\rX\ny\n", []chgRange{{1, 3}}, [][]string{{"x"}}, []int{-1, 1, 2}},                                // at the start
		{"a\r\r\r\nb\n", "a\r\r\r\nB\n", []chgRange{{5, 7}}, [][]string{{"b"}}, []int{0, -1, 2}},                        // "\r\r\r\n"
		{"a\n\rb\nc\n", "a\n\rB\nc\n", []chgRange{{3, 5}}, [][]string{{"b"}}, []int{0, -1, 2, 3}},                       // "\n\r"
		{"a\r\nb\rc\r\nd\r\n", "a\r\nb\rC\r\nd\r\n", []chgRange{{5, 8}}, [][]string{{"c"}}, []int{0, -1, 2, 3}},         // a CRLF file, one lone CR
		{"a\nb\nc\n", "a\nB\nc\n", []chgRange{{2, 4}}, [][]string{{"b"}}, []int{0, -1, 2, 3}},                           // LF only
		{"ab\ncd\n", "a\rb\ncd\n", []chgRange{{0, 4}}, [][]string{{"ab"}}, []int{-1, 1, 2}},                             // a lone CR put in
		{"a\rb\ncd\n", "ab\ncd\n", []chgRange{{0, 3}}, [][]string{{"a", "b"}}, []int{-1, 1, 2}},                         // one taken out
		{"a\r\r\nb\nc\n", "a\r\nb\nc\n", []chgRange{{0, 3}}, [][]string{{"a", ""}}, []int{-1, 1, 2, 3}},                 // one taken out before a CR LF
		{"a\r\nb\nc\n", "a\r\r\nb\nc\n", []chgRange{{0, 4}}, [][]string{{"a"}}, []int{-1, 1, 2, 3}},                     // one put in before a CR LF
		{"x\n1\r2\ny\n", "x\ny\n", []chgRange{{2, 2}}, [][]string{{"1", "2"}}, []int{0, 2, 3}},                          // removed rows holding a lone CR
		{"a\rb", "a\rB", []chgRange{{2, 3}}, [][]string{{"b"}}, []int{-1}},                                              // no last newline
		{"a\rb\nc", "a\rb\nC", []chgRange{{4, 5}}, [][]string{{"c"}}, []int{0, -1}},                                     // no last newline, below a lone CR
		{"a\r\r\nb\n", "a\rb\n", []chgRange{{2, 2}}, [][]string{{""}}, []int{-1, 2}},                                    // lines removed part way along a line
		{"\r\r\nx\nb\r\n", "\r\r\nb\r\n", []chgRange{{3, 3}}, [][]string{{"x"}}, []int{0, 2, 3}},                        // below "\r\r\n" at the start
		{"a\rb\nc\nd\n", "a\rb\nC\nd\n", []chgRange{{4, 6}}, [][]string{{"c"}}, []int{0, -1, 2, 3}},                     // below a lone CR mid-line
		{"a\r\r\nb\nc\nd\n", "a\r\r\nB\nc\nd\n", []chgRange{{4, 6}}, [][]string{{"b"}}, []int{0, -1, 2, 3, 4}},          // below "\r\r\n"
		{"a\r\r\nb\r\r\nc\nd\n", "a\r\r\nb\r\r\nX\nd\n", []chgRange{{8, 10}}, [][]string{{"c"}}, []int{0, 1, -1, 3, 4}}, // below two
		{"a\r\r\nb\nc\nd\n", "a\r\r\nc\nd\n", []chgRange{{4, 4}}, [][]string{{"b"}}, []int{0, 2, 3, 4}},                 // a deletion below "\r\r\n"
		{"p\rq\nr\n", "p\rq\nr\n", nil, nil, []int{0, 1, 2}},                                                            // unchanged
		{"\r", "\rz\n", []chgRange{{1, 3}}, [][]string{nil}, []int{-1, -1}},                                             // a line put in after a last lone CR
		{"z\n\r", "z\n", []chgRange{{2, 2}}, [][]string{{""}}, []int{0, -1}},                                            // a last lone CR taken out
		{"one\rtwo\nthree\n", "one\rtwo\nthree\nfour\n", []chgRange{{14, 19}}, [][]string{nil}, []int{0, 1, -1, 2}},     // appended
		{"k\rl\nm\n", "k\rL\nm\n", []chgRange{{2, 4}}, [][]string{{"l"}}, []int{-1, 1, 2}},                              // an edit after a lone CR on its line
		{"k\r\r\nm\n", "k\rX\r\nm\n", []chgRange{{2, 5}}, [][]string{{""}}, []int{-1, 1, 2}},                            // the same before a CR LF
		{"k\rl\r\nm\r\n", "k\rl\r\nm\r\nn\r\n", []chgRange{{8, 11}}, [][]string{nil}, []int{0, 1, -1, 2}},               // CRLF, appended
		{"k\rl\nm\r\n", "k\rl\nm\n", nil, nil, []int{0, 1, 2}},                                                          // a line end CR LF to LF only: no mark
		{"\r\r\r", "\r\r", []chgRange{{2, 2}}, [][]string{{""}}, []int{-1}},                                             // only lone CRs
		{"x\r\r\ny\n", "x\r\r\ny\nz\r\r\n", []chgRange{{6, 10}}, [][]string{nil}, []int{0, 1, -1, 2}},                   // put in with "\r\r\n"
		{"x\r\r\ny\nz\r\r\nw\n", "x\r\r\ny\nw\n", []chgRange{{6, 6}}, [][]string{{"z", ""}}, []int{0, 1, 3, 4}},         // taken out with "\r\r\n"
		{"\n\r\n\r", "\n\r\nX\r", []chgRange{{3, 5}}, [][]string{{""}}, []int{0, 1, -1}},                                // "\n\r" at the end
		{"a\nb\nc", "a\nb\nc", nil, nil, []int{0, 1, 2}},                                                                // LF only, no last newline
		{"a\r\nb\r\nc\r\n", "a\r\nB\r\nc\r\n", []chgRange{{3, 6}}, [][]string{{"b"}}, []int{0, -1, 2, 3}},               // CRLF only
	} {
		name := fmt.Sprintf("%q->%q", c.base, c.now)
		base, none := chgText([]byte(c.base))
		if none {
			t.Fatalf("%s: premise: base is text", name)
		}
		b, err := buffer.Open(bytes.NewReader([]byte(c.now)), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		snap := b.Snapshot()
		spans, baseLines, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok || !slices.Equal(spans, c.spans) {
			t.Errorf("%s: marks %v (ok %v), want %v", name, spans, ok, c.spans)
			continue
		}
		st := chgState{base: base}
		for i, bl := range baseLines {
			if got := st.baseLineStrings(baseRange{start: bl[0], end: bl[1]}); !slices.Equal(got, c.rows[i]) {
				t.Errorf("%s: hunk %d removed rows %q, want %q", name, i, got, c.rows[i])
			}
		}
		bspans, _, gl, ok := chgDiffGit(context.Background(), base, snap)
		if !ok || !slices.Equal(bspans, spans) {
			t.Errorf("%s: blame's marks %v, want the gutter's %v", name, bspans, spans)
		}
		text := snap.Text()
		var heads []int
		for l := range text.LineCount() {
			h, changed := mapBufLineToBase(text, bspans, gl, l)
			if changed {
				h = -1
			}
			heads = append(heads, h)
		}
		if !slices.Equal(heads, c.heads) {
			t.Errorf("%s: blame's base lines %v, want %v", name, heads, c.heads)
		}
	}
}

// A file past the size where the diff turns to Myers (changeset's 1 MiB)
// with lone CRs above an edit: the mark is the edited line's alone.
func TestLoneCRGutterPastBigCap(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("top\r\r\nmid\rdle\n")
	for i := range 120000 {
		fmt.Fprintf(&sb, "line %d\n", i)
	}
	raw := sb.String()
	if len(raw) <= 1<<20 {
		t.Fatalf("premise: %d bytes, want past 1 MiB", len(raw))
	}
	now := strings.Replace(raw, "line 80000\n", "LINE 80000\n", 1)
	base, _ := chgText([]byte(raw))
	b, err := buffer.Open(bytes.NewReader([]byte(now)), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	snap := b.Snapshot()
	spans, baseLines, ok := chgDiffSnap(context.Background(), base, snap)
	at := strings.Index(now, "LINE 80000\n")
	want := []chgRange{{at, at + len("LINE 80000\n")}}
	if !ok || !slices.Equal(spans, want) {
		t.Fatalf("marks %v (ok %v), want %v", spans, ok, want)
	}
	st := chgState{base: base}
	if got := st.baseLineStrings(baseRange{start: baseLines[0][0], end: baseLines[0][1]}); !slices.Equal(got, []string{"line 80000"}) {
		t.Errorf("removed rows %q, want the old line", got)
	}
	_, _, gl, _ := chgDiffGit(context.Background(), base, snap)
	text := snap.Text()
	line := text.OffsetToPoint(at).Line // git's line 80002: two lines above the first "line"
	if h, changed := mapBufLineToBase(text, spans, gl, line+1); changed || h != line+1 {
		t.Errorf("blame: line %d below the edit maps to %d (changed %v), want itself", line+1, h, changed)
	}
}
