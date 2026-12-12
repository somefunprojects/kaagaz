package rope

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestRandomEdits is R1, R2 and R4 after every random Replace, Slice and
// Editor batch, R3 and the line/iteration queries at sampled positions,
// and snapshot persistence: earlier Rope values never change.
func TestRandomEdits(t *testing.T) {
	rng := newRand(t)
	rounds := 300
	if testing.Short() {
		rounds = 40
	}
	for range rounds {
		alpha := alphabets[rng.IntN(len(alphabets))]
		model := randText(rng, alpha, rng.IntN(400))
		r := FromString(model)
		checkRope(t, r, model)
		type snap struct {
			r    Rope
			text string
		}
		var snaps []snap
		for op := range 60 {
			switch k := rng.IntN(10); {
			case k < 6:
				start := randBoundary(rng, model)
				end := start + rng.IntN(8)
				if rng.IntN(8) == 0 {
					end = start + rng.IntN(len(model)-start+1)
				}
				end = randBoundaryAt(model, min(end, len(model)))
				switch rng.IntN(4) { // edits at chunk seams exercise re-packing
				case 0:
					start = randSeam(rng, r)
					end = randBoundaryAt(model, min(start+rng.IntN(4), len(model)))
				case 1:
					end = randSeam(rng, r)
					start = randBoundaryAt(model, max(end-rng.IntN(4), 0))
				}
				text := randText(rng, alpha, 3)
				if rng.IntN(15) == 0 {
					text = randText(rng, alpha, 300)
				}
				r = r.Replace(start, end, text)
				model = model[:start] + text + model[end:]
			case k < 7:
				start := randBoundary(rng, model)
				end := randBoundaryAt(model, start+rng.IntN(len(model)-start+1))
				r, model = r.Slice(start, end), model[start:end]
			default:
				// A batch of edits applied back to front, as a change set does.
				e := NewEditor(r)
				var offs []int
				for range 1 + rng.IntN(10) {
					offs = append(offs, randBoundary(rng, model))
				}
				slices.Sort(offs)
				for i := len(offs) - 1; i >= 0; i-- {
					start := offs[i]
					end := start
					if i+1 < len(offs) {
						end = randBoundaryAt(model, min(start+rng.IntN(3), offs[i+1]))
					}
					text := randText(rng, alpha, 2)
					e.Replace(start, end, text)
					model = model[:start] + text + model[end:]
					if rng.IntN(5) == 0 {
						snaps = append(snaps, snap{e.Rope(), model})
					}
				}
				r = e.Rope()
			}
			checkRope(t, r, model)
			if op%5 == 0 {
				checkPositions(t, rng, r, model)
				checkIteration(t, rng, r, model)
			}
			if rng.IntN(4) == 0 {
				snaps = append(snaps, snap{r, model})
			}
		}
		for _, s := range snaps {
			if s.r.String() != s.text {
				t.Fatalf("snapshot changed")
			}
			checkChunks(t, s.r)
		}
	}
}

// randSeam returns the offset of a random chunk boundary of r.
func randSeam(rng *rand.Rand, r Rope) int {
	ss := seams(r)
	if len(ss) == 0 {
		return 0
	}
	return ss[rng.IntN(len(ss))]
}

// randBoundaryAt floors off to a rune boundary of s.
func randBoundaryAt(s string, off int) int { return floorRuneModel(s, off) }

// sampleOffsets returns every offset of s if it is short, else a sample
// that includes both ends.
func sampleOffsets(rng *rand.Rand, s string) []int {
	if len(s) <= 400 {
		offs := make([]int, len(s)+1)
		for i := range offs {
			offs[i] = i
		}
		return offs
	}
	offs := []int{0, len(s)}
	for range 300 {
		offs = append(offs, rng.IntN(len(s)+1))
	}
	return offs
}

// checkPositions is R3 plus every conversion compared with the model.
func checkPositions(t *testing.T, rng *rand.Rand, r Rope, s string) {
	t.Helper()
	runes, units := utf8.RuneCountInString(s), modelUTF16(s)
	for _, off := range sampleOffsets(rng, s) {
		for _, b := range []Bias{Left, Right} {
			if got, want := r.ClipOffset(off, b), modelClip(s, off, b); got != want {
				t.Fatalf("ClipOffset(%d, %v) = %d, want %d in %q", off, b, got, want, trunc(s))
			}
		}
		p := r.OffsetToPoint(off)
		if want := modelPoint(s, off); p != want {
			t.Fatalf("OffsetToPoint(%d) = %v, want %v", off, p, want)
		}
		pu := r.OffsetToPointUTF16(off)
		if want := modelPointUTF16(s, off); pu != want {
			t.Fatalf("OffsetToPointUTF16(%d) = %v, want %v", off, pu, want)
		}
		u := r.OffsetToUTF16(off)
		if want := modelUTF16(s[:floorRuneModel(s, off)]); u != want {
			t.Fatalf("OffsetToUTF16(%d) = %d, want %d", off, u, want)
		}
		n := r.OffsetToRune(off)
		if want := utf8.RuneCountInString(s[:floorRuneModel(s, off)]); n != want {
			t.Fatalf("OffsetToRune(%d) = %d, want %d", off, n, want)
		}

		// R3: round trips from clean offsets.
		clean := modelClip(s, off, Left)
		if got := r.PointToOffset(r.OffsetToPoint(clean), Left); got != clean {
			t.Fatalf("PointToOffset(OffsetToPoint(%d)) = %d", clean, got)
		}
		if got := r.PointUTF16ToOffset(r.OffsetToPointUTF16(clean), Right); got != clean {
			t.Fatalf("PointUTF16ToOffset(OffsetToPointUTF16(%d)) = %d", clean, got)
		}
		if rb := floorRuneModel(s, off); true {
			if got := r.UTF16ToOffset(r.OffsetToUTF16(rb), Left); got != rb {
				t.Fatalf("UTF16ToOffset(OffsetToUTF16(%d)) = %d", rb, got)
			}
			if got := r.RuneToOffset(r.OffsetToRune(rb)); got != rb {
				t.Fatalf("RuneToOffset(OffsetToRune(%d)) = %d", rb, got)
			}
		}
	}
	// Arbitrary (possibly out of range, mid-rune, mid-pair) inputs clip
	// like the model.
	lines := r.LineCount()
	for range 200 {
		line, col := rng.IntN(lines+2)-1, rng.IntN(40)-2
		if rng.IntN(10) == 0 {
			col = rng.IntN(5000)
		}
		for _, b := range []Bias{Left, Right} {
			if got, want := r.PointToOffset(Point{line, col}, b), modelPointToOffset(s, line, col, byteUnit, b); got != want {
				t.Fatalf("PointToOffset(%d:%d, %v) = %d, want %d in %q", line, col, b, got, want, trunc(s))
			}
			if got, want := r.PointUTF16ToOffset(PointUTF16{line, col}, b), modelPointToOffset(s, line, col, utf16Unit, b); got != want {
				t.Fatalf("PointUTF16ToOffset(%d:%d, %v) = %d, want %d in %q", line, col, b, got, want, trunc(s))
			}
		}
		u := rng.IntN(units+3) - 1
		for _, b := range []Bias{Left, Right} {
			if got, want := r.UTF16ToOffset(u, b), modelWalk(s, max(u, 0), utf16Unit, b); got != want {
				t.Fatalf("UTF16ToOffset(%d, %v) = %d, want %d", u, b, got, want)
			}
		}
		n := rng.IntN(runes+3) - 1
		if got, want := r.RuneToOffset(n), modelWalk(s, max(n, 0), runeUnit, Left); got != want {
			t.Fatalf("RuneToOffset(%d) = %d, want %d", n, got, want)
		}
	}
	// Lines: all of them if few, else a sample.
	for range min(lines, 100) {
		line := rng.IntN(lines)
		start, end := r.LineStart(line), r.LineEnd(line)
		if ws, we := modelLineStart(s, line), modelLineEnd(s, line); start != ws || end != we {
			t.Fatalf("line %d = [%d, %d), want [%d, %d)", line, start, end, ws, we)
		}
		if r.LineLen(line) != end-start {
			t.Fatalf("LineLen(%d) = %d", line, r.LineLen(line))
		}
	}
}

// checkIteration compares Chunks, ChunksReverse and a ByteCursor walk with
// the model.
func checkIteration(t *testing.T, rng *rand.Rand, r Rope, s string) {
	t.Helper()
	start := rng.IntN(len(s) + 1)
	end := start + rng.IntN(len(s)-start+1)
	var fwd, rev []string
	for c := range r.Chunks(start, end) {
		fwd = append(fwd, c)
	}
	for c := range r.ChunksReverse(start, end) {
		rev = append(rev, c)
	}
	slices.Reverse(rev)
	if got := strings.Join(fwd, ""); got != s[start:end] {
		t.Fatalf("Chunks(%d, %d) = %q, want %q", start, end, trunc(got), trunc(s[start:end]))
	}
	if !slices.Equal(fwd, rev) {
		t.Fatalf("ChunksReverse(%d, %d) differs from Chunks", start, end)
	}

	// Bytes forward, then runes back, then bytes back, from a random offset.
	off := rng.IntN(len(s) + 1)
	bc := r.Cursor(off)
	for i := off; i < min(len(s), off+600); i++ {
		if b, ok := bc.NextByte(); !ok || b != s[i] {
			t.Fatalf("NextByte at %d = %q %v, want %q", i, b, ok, s[i])
		}
	}
	if bc.Offset() == len(s) {
		if _, ok := bc.NextByte(); ok {
			t.Fatal("NextByte past the end")
		}
	}
	for pos := bc.Offset(); pos > max(0, off-600); {
		want, size := utf8.DecodeLastRuneInString(s[:pos])
		got, n := bc.PrevRune()
		if got != want || n != size {
			t.Fatalf("PrevRune at %d = %q/%d, want %q/%d", pos, got, n, want, size)
		}
		pos -= size
	}
	for pos := bc.Offset(); pos < min(len(s), off+600); {
		want, size := utf8.DecodeRuneInString(s[pos:])
		got, n := bc.NextRune()
		if got != want || n != size {
			t.Fatalf("NextRune at %d = %q/%d, want %q/%d", pos, got, n, want, size)
		}
		pos += size
	}
	for pos := bc.Offset(); pos > 0; pos-- {
		if b, ok := bc.PrevByte(); !ok || b != s[pos-1] {
			t.Fatalf("PrevByte at %d = %q %v", pos, b, ok)
		}
	}
	if _, ok := bc.PrevByte(); ok {
		t.Fatal("PrevByte before the start")
	}
	if r, n := bc.PrevRune(); r != utf8.RuneError || n != 0 {
		t.Fatal("PrevRune before the start")
	}
}

// TestSummaryMonoid checks that TextSummary.Add is associative with the
// zero value as identity, and that chunk summaries are a homomorphism:
// summarising a concatenation equals adding the parts' summaries.
func TestSummaryMonoid(t *testing.T) {
	rng := newRand(t)
	piece := func() string {
		for {
			s := randText(rng, alphabets[rng.IntN(len(alphabets))], 12)
			if len(s) <= maxChunk/3 {
				return s
			}
		}
	}
	for range 20000 {
		a, b, c := piece(), piece(), piece()
		if whole := a + b + c; !isBoundary(whole, len(a)) || !isBoundary(whole, len(a+b)) {
			continue // the rope never splits "\r\n"; see TextSummary.Add
		}
		sa, sb, sc := newChunk(a).Summary(), newChunk(b).Summary(), newChunk(c).Summary()
		if sa.Add(sb).Add(sc) != sa.Add(sb.Add(sc)) {
			t.Fatalf("Add not associative for %q %q %q", a, b, c)
		}
		if sa.Add(TextSummary{}) != sa || (TextSummary{}).Add(sa) != sa {
			t.Fatalf("zero is not the identity for %q", a)
		}
		if got, want := sa.Add(sb).Add(sc), newChunk(a+b+c).Summary(); got != want {
			t.Fatalf("Add of parts = %+v, summary of whole = %+v for %q", got, want, a+b+c)
		}
		if got, want := newChunk(a+b+c).Summary(), modelSummary(a+b+c); got != want {
			t.Fatalf("chunk summary = %+v, model %+v for %q", got, want, a+b+c)
		}
	}
}

// TestNoFragmentation is R5: a million single-rune inserts at random
// positions leave at most len/128+1 chunks.
func TestNoFragmentation(t *testing.T) {
	rng := newRand(t)
	inserts := 1_000_000
	if testing.Short() {
		inserts = 100_000
	}
	e := NewEditor(FromString(randText(rng, atoms, 1000)))
	for range inserts {
		off := e.Rope().ClipOffset(rng.IntN(e.Len()+1), Left)
		e.Replace(off, off, atoms[rng.IntN(len(atoms))])
	}
	r := e.Rope()
	limit := (r.Len()+minChunk-1)/minChunk + 1
	if n := r.t.Len(); n > limit {
		t.Fatalf("%d chunks for %d bytes, limit %d", n, r.Len(), limit)
	}
	checkChunks(t, r)
	t.Logf("%d bytes in %d chunks (limit %d), %.0f bytes/chunk", r.Len(), r.t.Len(), limit, float64(r.Len())/float64(r.t.Len()))
}
