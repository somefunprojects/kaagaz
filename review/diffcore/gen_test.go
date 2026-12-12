package diffcore

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// This file holds the test oracle (checkDiff) and the random generators of
// texts and edit scripts shared by the property tests, fuzz targets and
// benchmarks.

// checkDiff diffs a and b and checks the result every way we know: no
// fallback was needed, Verify passes, Apply round-trips in both directions,
// an independent line-based reconstruction agrees, and inner edits apply.
func checkDiff(t testing.TB, a, b []byte, o Options) Result {
	t.Helper()
	ta, tb := bytetext.New(a), bytetext.New(b)
	r, err := Diff(context.Background(), ta, tb, o)
	if err != nil {
		t.Fatalf("Diff: %v\nbase:   %q\ntarget: %q", err, a, b)
	}
	if r.Fallback != nil {
		t.Fatalf("Diff needed a fallback: %v\nbase:   %q\ntarget: %q", r.Fallback, a, b)
	}
	if err := Verify(ta, tb, r); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got, err := Apply(a, r.Hunks); err != nil || !bytes.Equal(got, b) {
		t.Fatalf("Apply(base) = %q, %v; want %q", got, err, b)
	}
	if got, err := Apply(b, Invert(r.Hunks)); err != nil || !bytes.Equal(got, a) {
		t.Fatalf("Apply(target, Invert) = %q, %v; want %q", got, err, a)
	}
	if got := rebuild(ta, tb, r.Hunks); !bytes.Equal(got, b) {
		t.Fatalf("line-based rebuild = %q, want %q", got, b)
	}
	for i, h := range r.Hunks {
		if h.Inner == nil {
			continue
		}
		if got := applyInner(h); !bytes.Equal(got, h.New) {
			t.Fatalf("hunk %d: inner edits give %q, want %q", i, got, h.New)
		}
	}
	if bytes.Equal(a, b) && len(r.Hunks) > 0 {
		t.Fatalf("equal texts gave %d hunks", len(r.Hunks))
	}
	if !bytes.Equal(a, b) && len(r.Hunks) == 0 {
		t.Fatalf("different texts gave no hunks")
	}
	return r
}

// rebuild reconstructs the target from base lines outside the hunks and
// target lines inside them, using only line ranges: an oracle independent
// of the byte offsets that Apply uses.
func rebuild(base, target *bytetext.Text, hs []Hunk) []byte {
	var out []byte
	a := 0
	for _, h := range hs {
		for ; a < h.Base.Start; a++ {
			out = append(out, base.Line(a)...)
		}
		for i := h.Target.Start; i < h.Target.End; i++ {
			out = append(out, target.Line(i)...)
		}
		a = h.Base.End
	}
	for ; a < base.Lines(); a++ {
		out = append(out, base.Line(a)...)
	}
	return out
}

// applyInner applies a hunk's inner edits to its Old bytes.
func applyInner(h Hunk) []byte {
	var out []byte
	pos := 0
	for _, e := range h.Inner {
		out = append(out, h.Old[pos:e.Base.Start]...)
		out = append(out, h.New[e.Target.Start:e.Target.End]...)
		pos = e.Base.End
	}
	return append(out, h.Old[pos:]...)
}

// gen generates texts and edit scripts. Lines are kept as byte slices with
// their terminators, so edits can change terminators like any other byte.
type gen struct{ r *rand.Rand }

func newGen(seed uint64) gen { return gen{rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))} }

var codeLines = []string{
	"func f() {", "}", "", "\treturn nil", "\tif err != nil {", "\t\treturn err", "\t}",
	"// comment", "x := 1", "\tx++", "type T struct {", "\tName string", ")", "import (",
	"\t\"fmt\"", "    indented with spaces", "\tfor i := range n {", "\t\tsum += i", "end",
	"{", "\t\t}", "case 1:", "default:", "\tfmt.Println(x, y)", "var (",
}

// eol returns a terminator according to style: 0 LF, 1 CRLF, 2 mixed, 3 CR
// heavy.
func (g gen) eol(style int) string {
	switch style {
	case 1:
		return "\r\n"
	case 2:
		return []string{"\n", "\r\n", "\r"}[g.r.IntN(3)]
	case 3:
		return []string{"\r", "\n"}[g.r.IntN(2)]
	}
	return "\n"
}

// line returns a random line content (no terminator) of the given flavour.
func (g gen) line(flavour int) []byte {
	switch flavour {
	case 0: // code
		return []byte(codeLines[g.r.IntN(len(codeLines))])
	case 1: // arbitrary bytes, terminators excluded
		b := make([]byte, g.r.IntN(12))
		for i := range b {
			for b[i] = byte(g.r.IntN(256)); b[i] == '\n' || b[i] == '\r'; b[i] = byte(g.r.IntN(256)) {
			}
		}
		return b
	case 2: // tiny alphabet: many duplicates, the hard case for alignment
		return []byte([]string{"a", "b", "", " a", "a "}[g.r.IntN(5)])
	}
	return []byte(fmt.Sprintf("line %d", g.r.IntN(1000)))
}

// text returns a random text as lines with terminators.
func (g gen) text(n int) (lines [][]byte, flavour, style int) {
	flavour, style = g.r.IntN(4), g.r.IntN(4)
	for range n {
		lines = append(lines, append(g.line(flavour), g.eol(style)...))
	}
	if n > 0 && g.r.IntN(4) == 0 { // drop the final terminator
		lines[n-1] = bytetext.TrimEOL(lines[n-1])
	}
	return lines, flavour, style
}

// mutate applies k random edits of the kinds reviewers meet in agent
// changes, plus byte-level hazards.
func (g gen) mutate(lines [][]byte, k, flavour, style int) [][]byte {
	out := make([][]byte, len(lines))
	copy(out, lines)
	pick := func() (int, int) { // a range [i, j) of out
		i := g.r.IntN(len(out) + 1)
		return i, i + g.r.IntN(len(out)-i+1)
	}
	for range k {
		i, j := pick()
		switch g.r.IntN(12) {
		case 0, 1: // insert lines
			var ins [][]byte
			for range 1 + g.r.IntN(5) {
				ins = append(ins, append(g.line(flavour), g.eol(style)...))
			}
			out = splice(out, i, i, ins)
		case 2: // delete lines
			out = splice(out, i, j, nil)
		case 3: // move a block
			block := append([][]byte(nil), out[i:j]...)
			out = splice(out, i, j, nil)
			to := g.r.IntN(len(out) + 1)
			out = splice(out, to, to, block)
		case 4: // duplicate a block
			out = splice(out, j, j, append([][]byte(nil), out[i:j]...))
		case 5: // reindent
			prefix := []string{"\t", "    ", " "}[g.r.IntN(3)]
			for x := i; x < j; x++ {
				if g.r.IntN(2) == 0 {
					out[x] = append([]byte(prefix), out[x]...)
				} else {
					out[x] = bytes.TrimLeft(out[x], " \t")
				}
			}
		case 6: // flip terminators
			for x := i; x < j; x++ {
				if c := bytetext.TrimEOL(out[x]); len(c) < len(out[x]) {
					out[x] = append(append([]byte(nil), c...), g.eol(g.r.IntN(4))...)
				}
			}
		case 7: // change one line
			if i < len(out) {
				out[i] = append(g.line(g.r.IntN(4)), g.eol(style)...)
			}
		case 8: // invalid UTF-8, NUL, bidi control or trailing space in a line
			if i < len(out) {
				c := bytetext.TrimEOL(out[i])
				hazard := []string{"\xff", "\x00", "‮", " ", "\xe2\x80"}[g.r.IntN(5)]
				out[i] = append(append(append([]byte(nil), c...), hazard...), out[i][len(c):]...)
			}
		case 9: // toggle the final terminator
			if n := len(out); n > 0 {
				if c := bytetext.TrimEOL(out[n-1]); len(c) < len(out[n-1]) {
					out[n-1] = c
				} else {
					out[n-1] = append(append([]byte(nil), c...), '\n')
				}
			}
		case 10: // toggle a BOM on the first line
			if len(out) > 0 {
				if b, ok := bytes.CutPrefix(out[0], []byte(bytetext.UTF8BOM)); ok {
					out[0] = b
				} else {
					out[0] = append([]byte(bytetext.UTF8BOM), out[0]...)
				}
			}
		case 11: // rename: replace a token everywhere in a range
			for x := i; x < j; x++ {
				out[x] = bytes.ReplaceAll(out[x], []byte("x"), []byte("value"))
			}
		}
	}
	// An unterminated line must stay last, or the edit would have joined
	// two lines. Terminate any that moved.
	for x := 0; x+1 < len(out); x++ {
		if bytetext.LineEOL(out[x]) == bytetext.NoEOL {
			out[x] = append(append([]byte(nil), out[x]...), '\n')
		}
	}
	return out
}

func splice(s [][]byte, i, j int, ins [][]byte) [][]byte {
	out := make([][]byte, 0, len(s)-(j-i)+len(ins))
	out = append(out, s[:i]...)
	out = append(out, ins...)
	return append(out, s[j:]...)
}

// pair returns a random base and target of about n lines.
func (g gen) pair(n int) (a, b []byte) {
	lines, flavour, style := g.text(n)
	mutated := g.mutate(lines, 1+g.r.IntN(6), flavour, style)
	return bytes.Join(lines, nil), bytes.Join(mutated, nil)
}
