package rope

import (
	"flag"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// This file holds the naive reference model the rope is checked against:
// every expected value is recomputed from a plain string by brute force.

var seedFlag = flag.Uint64("seed", 0, "seed for randomised tests (0 picks one from the clock)")

func newRand(t testing.TB) *rand.Rand {
	seed := *seedFlag
	if seed == 0 {
		seed = uint64(time.Now().UnixNano())
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("reproduce with: go test ./text/rope -run '%s' -seed %d", t.Name(), seed)
		}
	})
	return rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15))
}

// atoms are the pieces random text is made of: ASCII, line endings of all
// kinds, 2/3/4-byte UTF-8 (the 4-byte ones are surrogate pairs in UTF-16),
// a ZWJ emoji sequence and a combining mark.
var atoms = []string{
	"a", "b", "z", " ", "\t", "\n", "\n", "\r\n", "\r",
	"é", "中", "😀", "𐐀", "👩‍💻", "é",
}

// alphabets skew the mix: everything, line-ending soup (so chunks often end
// in '\r' and edits often create or break "\r\n" pairs at chunk seams), and
// wide runes only (so cut points often fall inside sequences).
var alphabets = [][]string{
	atoms,
	{"\r", "\n", "\r\n", "x"},
	{"😀", "中", "é", "\n", "👩‍💻"},
}

func randText(rng *rand.Rand, alphabet []string, maxAtoms int) string {
	var b strings.Builder
	n := rng.IntN(maxAtoms + 1)
	for range n {
		if rng.IntN(200) == 0 { // a very long line
			b.WriteString(strings.Repeat("x", 300+rng.IntN(3000)))
			continue
		}
		b.WriteString(alphabet[rng.IntN(len(alphabet))])
	}
	return b.String()
}

// randBoundary returns a random rune boundary of s (possibly between '\r'
// and '\n', which is a legal edit position).
func randBoundary(rng *rand.Rand, s string) int {
	off := rng.IntN(len(s) + 1)
	for off < len(s) && !utf8.RuneStart(s[off]) {
		off--
	}
	return off
}

func modelUTF16(s string) int {
	n := 0
	for _, r := range s {
		n += utf16Width(r)
	}
	return n
}

func utf16Width(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

func floorRuneModel(s string, off int) int {
	for off > 0 && off < len(s) && !utf8.RuneStart(s[off]) {
		off--
	}
	return off
}

func modelLines(s string) []string { return strings.Split(s, "\n") }

func modelLineStart(s string, line int) int {
	off := 0
	for _, l := range modelLines(s)[:line] {
		off += len(l) + 1
	}
	return off
}

func modelLineEnd(s string, line int) int {
	lines := modelLines(s)
	end := modelLineStart(s, line) + len(lines[line])
	if line < len(lines)-1 && strings.HasSuffix(lines[line], "\r") {
		end--
	}
	return end
}

func modelSummary(s string) TextSummary {
	lines := modelLines(s)
	sum := TextSummary{
		Bytes:    len(s),
		Runes:    utf8.RuneCountInString(s),
		UTF16:    modelUTF16(s),
		Newlines: len(lines) - 1,
	}
	last := lines[len(lines)-1]
	sum.TailBytes = len(last)
	sum.TailUTF16 = modelUTF16(last)
	for i, l := range lines {
		n := len(l)
		if i < len(lines)-1 && strings.HasSuffix(l, "\r") {
			n-- // the '\r' of a CRLF terminator
		}
		if i == 0 {
			sum.HeadBytes = n
		}
		if n > sum.WidestLine {
			sum.WidestLine, sum.WidestRow = n, i
		}
	}
	return sum
}

func modelPoint(s string, off int) Point {
	line := strings.Count(s[:off], "\n")
	return Point{line, off - (strings.LastIndexByte(s[:off], '\n') + 1)}
}

func modelPointUTF16(s string, off int) PointUTF16 {
	off = floorRuneModel(s, off)
	start := strings.LastIndexByte(s[:off], '\n') + 1
	return PointUTF16{strings.Count(s[:off], "\n"), modelUTF16(s[start:off])}
}

// modelClip moves off to a rune boundary not inside "\r\n".
func modelClip(s string, off int, b Bias) int {
	off = min(max(off, 0), len(s))
	step := -1
	if b == Right {
		step = 1
	}
	for off > 0 && off < len(s) && (!utf8.RuneStart(s[off]) || s[off-1] == '\r' && s[off] == '\n') {
		off += step
	}
	return off
}

// modelPointToOffset walks the runes of the line counting cols in the
// given unit.
func modelPointToOffset(s string, line, col int, u unit, b Bias) int {
	lines := modelLines(s)
	switch {
	case line < 0:
		return 0
	case line >= len(lines):
		return len(s)
	}
	pos, end, cur := modelLineStart(s, line), modelLineEnd(s, line), 0
	for pos < end && cur < col {
		r, size := utf8.DecodeRuneInString(s[pos:])
		w := 1
		switch u {
		case byteUnit:
			w = size
		case utf16Unit:
			w = utf16Width(r)
		}
		if cur+w > col {
			if b == Right {
				pos += size
			}
			return pos
		}
		cur, pos = cur+w, pos+size
	}
	return pos
}

// modelWalk returns the offset after target units (utf16Unit or runeUnit).
func modelWalk(s string, target int, u unit, b Bias) int {
	cur := 0
	for pos, r := range s {
		if cur >= target {
			return pos
		}
		w := 1
		if u == utf16Unit {
			w = utf16Width(r)
		}
		if cur+w > target {
			if b == Right {
				return pos + utf8.RuneLen(r)
			}
			return pos
		}
		cur += w
	}
	return len(s)
}

// checkChunks verifies R2 for every chunk of r.
func checkChunks(t *testing.T, r Rope) {
	t.Helper()
	c := r.t.Seek(func(TextSummary) bool { return true })
	prev := ""
	for {
		ch, ok := c.Item()
		if !ok {
			break
		}
		last := c.Index() == r.t.Len()-1
		switch {
		case !utf8.ValidString(ch.s):
			t.Fatalf("chunk %d is not valid UTF-8: %q", c.Index(), ch.s)
		case len(ch.s) == 0 || len(ch.s) > maxChunk:
			t.Fatalf("chunk %d has %d bytes", c.Index(), len(ch.s))
		case len(ch.s) < minChunk && !last:
			t.Fatalf("chunk %d of %d has %d bytes", c.Index(), r.t.Len(), len(ch.s))
		case strings.HasSuffix(prev, "\r") && strings.HasPrefix(ch.s, "\n"):
			t.Fatalf("chunks %d and %d split a CRLF", c.Index()-1, c.Index())
		case newChunk(ch.s).sum != ch.sum:
			t.Fatalf("chunk %d has a stale summary", c.Index())
		}
		prev = ch.s
		c.Next()
	}
}

// checkRope verifies R1, R2 and R4.
func checkRope(t *testing.T, r Rope, want string) {
	t.Helper()
	if got := r.String(); got != want {
		t.Fatalf("String() = %q\nwant       %q", trunc(got), trunc(want))
	}
	checkChunks(t, r)
	if got, w := r.Summary(), modelSummary(want); got != w {
		t.Fatalf("Summary() = %+v\nwant        %+v", got, w)
	}
}

func trunc(s string) string {
	if len(s) > 300 {
		return s[:150] + "…" + s[len(s)-150:]
	}
	return s
}

// bytesSource draws numbers from fuzz input, and zeros once it runs out,
// so that fuzz targets can drive the same generators as the property tests.
type bytesSource []byte

func (b *bytesSource) IntN(n int) int {
	if len(*b) == 0 {
		return 0
	}
	v := int((*b)[0])
	*b = (*b)[1:]
	if n > 256 && len(*b) > 0 {
		v = v<<8 | int((*b)[0])
		*b = (*b)[1:]
	}
	return v % n
}
