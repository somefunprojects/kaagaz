package view

import (
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Where a long line may be cut into pieces.
//
// A piece of a long line is shaped and laid out on its own, so a cut has to
// be a place where that changes nothing: a grapheme cluster boundary at
// which no shaping context is lost. Which of those places become cuts is a
// function of the text near the place and of nothing else: not of how the
// rope happens to store the line, and not of the edits that led to the
// text. So the same line is always cut the same way, and an edit moves only
// the cuts near it.
//
// Places, by how good they are (cutClass):
//
//	1  a break opportunity: the start of a word after blanks, or either
//	   side of a wide character where a row may break (breakBefore). A row
//	   can end there anyway and no script shapes across it.
//	2  between two characters that never share a cluster: two ASCII
//	   characters, or two characters neither of which attaches to its
//	   neighbour (glue). Cluster-safe. Shaping-safe for scripts that shape
//	   within a cluster; a cursive script (Arabic, Mongolian) loses its
//	   joining there, and a ligature or a kerning pair of a proportional
//	   font its adjustment.
//	3  before a blank that follows an ASCII character: the last resort of an
//	   arithmetic cut in a long run of blanks.
//
// Content cuts (cutScan). Every place has a hash of the eight bytes that
// end with its first character. A place of class 1 qualifies if its hash is
// below a threshold; it is a cut if no place of class 1 qualified in the
// cutR bytes before it. A place of class 2 qualifies likewise, and is a cut
// if nothing qualified in the cutR bytes before it and there is no place of
// class 1 within cutR bytes on either side: a line is cut inside a word
// only where there is no word start near. No cut is within cutR bytes of
// either end of the line. (A place of class 2 is only looked at where no
// place of class 1 lies in the cutR bytes before it, so it is those that
// count as having qualified.) So cuts are at least cutR bytes apart, each
// is decided by the text from 2*cutR+8 bytes before it to cutR bytes after
// it, and where nothing qualifies for a long stretch (a line of one
// repeated word: hashes repeat with the text) there is none.
//
// Arithmetic cuts. A stretch between two content cuts (a span) that is
// cutL*3/2 bytes or longer is cut every cutL bytes from its start, each cut
// moved forward to the best place within cutSnap bytes (snapCut). Where
// there is no place of any class in those bytes (a run of regional
// indicators, of conjoining jamo, a base with a thousand marks: whether a
// place there is a boundary cannot be told from its two neighbours), the
// cut is the first grapheme cluster boundary from the nominal place on, as
// the segmenter the caret stops use finds it (lineRef.cutAt), however far
// that is: a cluster longer than a piece is one piece, and the pieces whose
// nominal places it covers are empty and skipped. A cut is never anything
// but a cluster boundary. These cuts are not stored: they are a function of
// the span's text from its start to the cut (to the nearest certain
// boundary before the nominal place, in fact) and of the text up to the end
// of the cluster there, worked out when a piece is looked at.

const (
	cutR    = 768  // content cuts are at least this far apart
	cutL    = 2048 // nominal piece of a span with no content cut inside
	cutSnap = 256  // how far an arithmetic cut goes for a better place

	hashK = 0x9E3779B97F4A7C15
	// qualifying thresholds on the top 32 bits of the hash
	thrWord  = 1 << 32 / 256  // word starts: about one in six bytes of prose
	thrWide  = 1 << 32 / 512  // between wide characters: one in three bytes
	thrAscii = 1 << 32 / 1536 // between ASCII characters: every byte
	thrOther = 1 << 32 / 512  // between other characters
)

// glueRune reports whether r can share a grapheme cluster with a neighbour
// whatever that neighbour is: it attaches to what is before it (combining
// marks, joiners, variation selectors, modifiers), or to what follows it
// (prepended marks), or forms clusters by pairing (Hangul jamo, regional
// indicators). Between two runes that are both not glue there is always a
// cluster boundary, whatever stands around them: every rule of UAX #29 that
// joins two characters needs one of these on one side of the join.
func glueRune(r rune) bool {
	switch {
	case r < 0x80:
		return false // CR LF aside, which a line's content never holds
	case r == 0x200d, r >= 0x1100 && r <= 0x11ff, r >= 0xa960 && r <= 0xa97f, r >= 0xd7b0 && r <= 0xd7ff,
		r >= 0x1f1e6 && r <= 0x1f1ff:
		return true
	}
	s := string(r)
	return uniseg.GraphemeClusterCount("a"+s) == 1 || uniseg.GraphemeClusterCount(s+"a") == 1
}

// glueTab remembers glueRune.
type glueTab struct {
	known, val [0x10000 / 64]uint64
	hi         map[rune]bool
	// the characters that do not start a row, and those that do not end
	// one (wrap.go), as bit sets: breakBefore without its string searches
	noStart, noEnd [0x10000 / 64]uint64
	kinsoku        bool
}

// wideBreakOK is breakBefore for two characters neither of which is a
// blank and one of which is wide.
func (t *glueTab) wideBreakOK(p, c rune) bool {
	if !t.kinsoku {
		for _, r := range noRowStart {
			t.noStart[r>>6] |= 1 << (r & 63)
		}
		for _, r := range noRowEnd {
			t.noEnd[r>>6] |= 1 << (r & 63)
		}
		t.kinsoku = true
	}
	return !(c < 0x10000 && t.noStart[c>>6]&(1<<(c&63)) != 0) && !(p < 0x10000 && t.noEnd[p>>6]&(1<<(p&63)) != 0)
}

func (t *glueTab) glue(r rune) bool {
	if r < 0x80 {
		return false
	}
	if r >= 0x10000 {
		g, ok := t.hi[r]
		if !ok {
			if t.hi == nil {
				t.hi = map[rune]bool{}
			}
			g = glueRune(r)
			t.hi[r] = g
		}
		return g
	}
	i, bit := r>>6, uint64(1)<<(r&63)
	if t.known[i]&bit == 0 {
		t.known[i] |= bit
		if glueRune(r) {
			t.val[i] |= bit
		}
	}
	return t.val[i]&bit != 0
}

// cutClass is how good a place to cut the boundary between p and c is: 0
// is none, then see the list above.
func (t *glueTab) cutClass(p, c rune) int {
	if c == ' ' || c == '\t' {
		if p >= 0 && p < 0x80 {
			return 3
		}
		return 0
	}
	switch {
	case p < 0, t.glue(c):
		return 0
	case p == ' ' || p == '\t':
		return 1
	case t.glue(p):
		return 0
	case (wideBreak(p) || wideBreak(c)) && t.wideBreakOK(p, c):
		return 1
	}
	return 2
}

// cutMark is a cut and what the scan had counted of the text before it.
type cutMark struct {
	pos  int     // column
	cols int     // printable ASCII characters
	odd  int     // other characters
	est  float64 // estimated advance of what cols does not count
	// rtl: characters of right-to-left script (isRTL). Kept for the whole
	// line (longLayout.rtl), exact through every edit; spans do not hold it.
	rtl int
}

func (a cutMark) sub(b cutMark) cutMark {
	return cutMark{a.pos - b.pos, a.cols - b.cols, a.odd - b.odd, a.est - b.est, a.rtl - b.rtl}
}

// estTab is what a character is taken to be wide before it has been shaped:
// each ASCII character as measured alone, and one measured value each for
// wide characters, marks and the rest. Unseen text is placed by it; text
// that has been laid out is placed by its layout.
type estTab struct {
	ok                bool
	mono              bool // printable ASCII all has the advance charW: then it is counted in cutMark.cols
	asc               [128]float32
	wide, mark, other float32
	charW             float32
	glue              *glueTab
}

func (t *estTab) of(r rune) float32 {
	switch {
	case r < 0x80:
		return t.asc[r]
	case t.glue.glue(r):
		return t.mark
	case wideBreak(r):
		return t.wide
	}
	return t.other
}

// cutScan reads a line, or a stretch of one, from left to right and finds
// its content cuts.
type cutScan struct {
	t   *estTab
	n   int  // the line's length
	pos int  // the column of the next byte
	p   rune // the character before pos; -1: not known
	w   uint64

	lastCandA, lastQA, lastQB int
	pend                      cutMark
	hasPend                   bool

	cutMark // counted so far (pos unused)
	cuts    []cutMark
}

const never = -1 << 60

func newCutScan(t *estTab, n, from int) *cutScan {
	return &cutScan{t: t, n: n, pos: from, p: -1, lastCandA: never, lastQA: never, lastQB: never}
}

// at is the count so far, as a mark at the current column.
//
//go:norace
func (sc *cutScan) at() cutMark {
	m := sc.cutMark
	m.pos = sc.pos
	return m
}

//go:norace
func (sc *cutScan) emit(m cutMark) { sc.cuts = append(sc.cuts, m) }

// candA is a place of class 1 at the current column.
//
//go:norace
func (sc *cutScan) candA(thr uint32) {
	pos := sc.pos
	if sc.hasPend {
		if pos-sc.pend.pos > cutR {
			sc.emit(sc.pend)
		}
		sc.hasPend = false // else: a word start within reach of it
	}
	sc.lastCandA = pos
	if uint32((sc.w*hashK)>>32) < thr {
		if pos-sc.lastQA >= cutR && pos >= cutR {
			sc.emit(sc.at())
		}
		sc.lastQA = pos
	}
}

// candB is a place of class 2 at the current column that qualifies.
//
//go:norace
func (sc *cutScan) candB() {
	pos := sc.pos
	if sc.hasPend && pos-sc.pend.pos > cutR {
		sc.emit(sc.pend)
		sc.hasPend = false
	}
	ok := pos-max(sc.lastQA, sc.lastQB) >= cutR && pos >= cutR
	sc.lastQB = pos
	if ok {
		sc.pend, sc.hasPend = sc.at(), true // a cut unless a word start follows within cutR
	}
}

// asciiKind says, for an ASCII byte: 1 it is printable and not a blank, 2
// it is a blank, 4 it is counted in cols, 8 it is not (a control character,
// a tab).
var asciiKind = func() (k [128]uint8) {
	for b := range k {
		switch {
		case b == ' ':
			k[b] = 2 | 4
		case b == '\t':
			k[b] = 2 | 8
		case b > ' ' && b < 0x7f:
			k[b] = 1 | 4
		default:
			k[b] = 8
		}
	}
	return k
}()

// feed reads s, which continues the text at the current column and holds
// whole characters.
//
// The loop over plain ASCII takes no branch that depends on where the
// words are (a branch per word start is mispredicted often enough to
// triple the cost of reading a line of prose): whether a byte starts a
// word, and whether that place qualifies, are computed as numbers, and
// the only branches are on the rare outcomes.
//
// (go:norace: the loop reads an immutable string and the scan's own state,
// which no other goroutine can have; instrumented, every byte of a line
// costs forty times as much and the race build cannot hold the frame-time
// tests. What it calls on shared state, glueTab, stays instrumented.)
//
//go:norace
func (sc *cutScan) feed(s string) {
	t := sc.t
	// the state the loop turns over for every byte, kept out of memory
	w, p, pos, cols, lastA := sc.w, sc.p, sc.pos, sc.cols, sc.lastCandA
	pend := sc.pendBit()
	pBlank := uint64(0)
	if p == ' ' || p == '\t' {
		pBlank = 1
	}
	mono := t.mono
	for i := 0; i < len(s); {
		b := s[i]
		if b < 0x80 {
			k := uint64(asciiKind[b])
			w = w<<8 | uint64(b)
			h := (w * hashK) >> 32
			cand := pBlank & k          // 1: a word starts here
			qual := (h - thrWord) >> 63 // 1: its hash is below the threshold
			if cand&(qual|pend) != 0 || p >= 0x80 || pos-lastA > cutR || k&8 != 0 {
				// one of the rare cases
				switch {
				case k&1 == 0: // a blank or a control character: no place
				case cand != 0:
					sc.w, sc.p, sc.pos, sc.cols = w, p, pos, cols
					sc.candA(thrWord)
					pend = 0
				case p >= 0x80:
					sc.w, sc.p, sc.pos, sc.cols, sc.lastCandA = w, p, pos, cols, lastA
					sc.other(rune(b))
					lastA, pend = sc.lastCandA, sc.pendBit()
				case p >= 0 && h < thrAscii: // and no word start in the cutR bytes before
					if pos-lastA > cutR {
						sc.w, sc.p, sc.pos, sc.cols = w, p, pos, cols
						sc.candB()
						pend = sc.pendBit()
					}
				}
				if k&8 != 0 {
					sc.odd++
					sc.est += float64(t.asc[b])
				}
			}
			m := -int(cand)
			lastA = pos&m | lastA&^m
			cols += int(k >> 2 & 1)
			if !mono && k&4 != 0 {
				sc.est += float64(t.asc[b])
			}
			pBlank = k >> 1 & 1
			p = rune(b)
			pos++
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		for k := 0; k < size; k++ {
			w = w<<8 | uint64(s[i+k])
		}
		sc.w, sc.p, sc.pos, sc.cols, sc.lastCandA = w, p, pos, cols, lastA
		sc.other(r)
		lastA, pend = sc.lastCandA, sc.pendBit()
		sc.odd++
		sc.est += float64(t.of(r))
		if r >= 0x0590 && isRTL(r) {
			sc.rtl++
		}
		pBlank = 0
		p = r
		pos += size
		i += size
	}
	sc.w, sc.p, sc.pos, sc.cols, sc.lastCandA = w, p, pos, cols, lastA
}

func (sc *cutScan) pendBit() uint64 {
	if sc.hasPend {
		return 1
	}
	return 0
}

// other is the place before c at the current column, where c or the
// character before it is not ASCII.
//
//go:norace
func (sc *cutScan) other(c rune) {
	switch sc.t.glue.cutClass(sc.p, c) {
	case 1:
		if sc.p == ' ' || sc.p == '\t' {
			sc.candA(thrWord)
		} else {
			sc.candA(thrWide)
		}
	case 2:
		if sc.pos-sc.lastCandA > cutR && uint32((sc.w*hashK)>>32) < thrOther {
			sc.candB()
		}
	}
}

// finish ends the scan. end says the scan reached the end of the line;
// otherwise a place whose cutR bytes of text to the right were not all
// read is left undecided.
func (sc *cutScan) finish(end bool) {
	if sc.hasPend && (end || sc.pos-sc.pend.pos > cutR) {
		sc.emit(sc.pend)
	}
	sc.hasPend = false
	if end {
		for len(sc.cuts) > 0 && sc.n-sc.cuts[len(sc.cuts)-1].pos < cutR {
			sc.cuts = sc.cuts[:len(sc.cuts)-1]
		}
	}
}

// snapCut is the place an arithmetic cut wanted at column at of text goes
// to: the first place of the best class there is in the cutSnap bytes from
// at on. It reports false if there is none: the caller then takes the first
// grapheme cluster boundary of the line at or after at, found by the
// segmentation the caret stops use (lineText.clusterAt), however far that is.
// There is no other fallback: a cut is a place of a class, which is a
// cluster boundary by the argument at glueRune, or a boundary the segmenter
// found. text starts before at (one character, so that the place at at
// itself can be judged) unless at is 0, and reaches cutSnap bytes past it or
// to the end of the line.
func (t *glueTab) snapCut(text string, at int) (int, bool) {
	best, bestClass := -1, 4
	p := rune(-1)
	for i := 0; i < len(text) && i < at+cutSnap; {
		r, size := utf8.DecodeRuneInString(text[i:])
		if i >= at {
			if c := t.cutClass(p, r); c > 0 && c < bestClass {
				best, bestClass = i, c
				if c == 1 {
					break
				}
			}
		}
		p = r
		i += size
	}
	return best, best >= 0
}

// ---------------------------------------------------------------- certain boundaries

// glue0 reports whether r attaches to a neighbour whatever that neighbour
// is, as the segmenter sees it (glueRune without the pairing characters):
// it joins the cluster before it (Extend, ZWJ, SpacingMark) or the one
// after it (Prepend). Remembered: lock-free for the basic plane, a map
// beyond it. Safe for use from several goroutines.
func glue0(r rune) bool {
	if r < 0x80 {
		return false
	}
	if r >= 0x10000 {
		if v, ok := glue0Hi.Load(r); ok {
			return v.(bool)
		}
		g := glue0Slow(r)
		glue0Hi.Store(r, g)
		return g
	}
	i, bit := r>>6, uint64(1)<<(r&63)
	if glue0Known[i].Load()&bit == 0 {
		if glue0Slow(r) {
			glue0Val[i].Or(bit)
		}
		glue0Known[i].Or(bit) // after the value: a reader that sees it sees the value
	}
	return glue0Val[i].Load()&bit != 0
}

var (
	glue0Known, glue0Val [0x10000 / 64]atomic.Uint64
	glue0Hi              sync.Map
)

func glue0Slow(r rune) bool {
	s := string(r)
	return uniseg.GraphemeClusterCount("a"+s) == 1 || uniseg.GraphemeClusterCount(s+"a") == 1
}

func isRI(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

// isHangul: conjoining jamo and precomposed syllables, which join by pairs
// (UAX #29 GB6 to GB8).
func isHangul(r rune) bool {
	return r >= 0x1100 && r <= 0x11ff || r >= 0xa960 && r <= 0xa97f || r >= 0xac00 && r <= 0xd7ff
}

// certainBoundary reports that between p and c there is a grapheme cluster
// boundary whatever text stands before p and after c. It is the test for a
// place from which segmenting may start (safeStart, lineText.window).
//
// Why it is certain. Every rule of UAX #29 that joins p and c either looks
// at p and c alone (Hangul, GB6 to GB8: asked of the segmenter for the
// pair), or needs c to attach backwards (GB9, GB9a) or p to attach forwards
// (GB9b): glue0; or it looks further back than p, and then p is an Extend
// or a ZWJ (GB9c, GB11: glue0(p)) or both are regional indicators (GB12,
// GB13: whether two indicators pair depends on how many stand before them).
// A place that passes all of these is a boundary under every rule.
func certainBoundary(p, c rune) bool {
	if p < 0x80 && c < 0x80 {
		return true // CR LF aside, which a line's content never holds
	}
	if glue0(p) || glue0(c) || isRI(p) && isRI(c) {
		return false
	}
	if isHangul(p) && isHangul(c) {
		return uniseg.GraphemeClusterCount(string(p)+string(c)) == 2
	}
	return true
}
