package rope

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"
)

var edgeAlphabets = map[string][]string{
	"multibyte":  {"😀", "中", "é", "𐐀", "ß"},
	"crlf":       {"\r", "\n"},
	"emptylines": {"\n", "\n", "\n", "\r\n", "a"},
	"giantline":  {"x", "y", "😀", "\r"},
}

func edgeText(rng *rand.Rand, alpha []string, n int) string {
	var b strings.Builder
	for range n {
		b.WriteString(alpha[rng.IntN(len(alpha))])
	}
	return b.String()
}

// seams returns the offsets of all chunk boundaries of r.
func seams(r Rope) []int {
	var out []int
	off := 0
	for c := range r.Chunks(0, r.Len()) {
		off += len(c)
		out = append(out, off)
	}
	return out
}

func floorB(s string, i int) int {
	i = max(0, min(i, len(s)))
	for i < len(s) && i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

// Long runs of edits concentrated at chunk seams: delete the middle of a
// chunk pair, insert lone \r / \n on either side of seams; Editor batches
// with a snapshot after every single edit; all snapshots verified at end.
func TestSeamStorm(t *testing.T) {
	rng := newRand(t)
	for name, alpha := range edgeAlphabets {
		t.Run(name, func(t *testing.T) {
			for round := 0; round < 30; round++ {
				n := 50 + rng.IntN(3000)
				if name == "giantline" {
					n = 2000 + rng.IntN(20000)
				}
				model := edgeText(rng, alpha, n)
				r := FromString(model)
				type snap struct {
					r Rope
					s string
				}
				var snaps []snap
				ed := NewEditor(r)
				for op := 0; op < 200; op++ {
					cur := ed.Rope()
					ss := seams(cur)
					var start, end int
					switch rng.IntN(5) {
					case 0: // delete across a seam, removing the middle
						if len(ss) > 1 {
							k := ss[rng.IntN(len(ss)-1)]
							start = floorB(model, k-1-rng.IntN(130))
							end = floorB(model, k+1+rng.IntN(130))
						}
					case 1: // insert right at a seam
						if len(ss) > 0 {
							start = ss[rng.IntN(len(ss))]
						}
						end = start
					case 2: // delete whole chunks exactly
						if len(ss) > 2 {
							i := rng.IntN(len(ss) - 2)
							start, end = ss[i], ss[i+1+rng.IntN(len(ss)-i-1)]
						}
					default:
						start = floorB(model, rng.IntN(len(model)+1))
						end = floorB(model, start+rng.IntN(5))
					}
					if end < start {
						start, end = end, start
					}
					text := ""
					switch rng.IntN(6) {
					case 0:
						text = "\r"
					case 1:
						text = "\n"
					case 2:
						text = edgeText(rng, alpha, rng.IntN(300))
					case 3:
						text = ""
					default:
						text = edgeText(rng, alpha, 1+rng.IntN(3))
					}
					ed.Replace(start, end, text)
					model = model[:start] + text + model[end:]
					if rng.IntN(2) == 0 {
						snaps = append(snaps, snap{ed.Rope(), model})
					}
					if op%25 == 0 {
						checkRope(t, ed.Rope(), model)
					}
				}
				r = ed.Rope()
				checkRope(t, r, model)
				checkPositions(t, rng, r, model)
				for _, sn := range snaps {
					if sn.r.String() != sn.s {
						t.Fatalf("snapshot changed")
					}
					checkChunks(t, sn.r)
				}
			}
		})
	}
}

// Cursor at Len() and conversions at EOF on multi-level trees.
func TestEOF(t *testing.T) {
	sizes := []int{0, 1, 300, 5000, 60000}
	if testing.Short() {
		sizes = sizes[:4] // 60000 in scripts/check full
	}
	rng := newRand(t)
	for _, alpha := range edgeAlphabets {
		for _, n := range sizes {
			s := edgeText(rng, alpha, n)
			r := FromString(s)
			bc := r.Cursor(len(s))
			if _, ok := bc.NextByte(); ok {
				t.Fatal("NextByte at EOF")
			}
			if rr, sz := bc.NextRune(); rr != utf8.RuneError || sz != 0 {
				t.Fatal("NextRune at EOF")
			}
			want, wsz := utf8.DecodeLastRuneInString(s)
			got, gsz := bc.PrevRune()
			if len(s) > 0 && (got != want || gsz != wsz) {
				t.Fatalf("PrevRune at EOF = %q,%d want %q,%d", got, gsz, want, wsz)
			}
			// forward then back across the whole text
			bc = r.Cursor(0)
			var b strings.Builder
			for {
				c, ok := bc.NextByte()
				if !ok {
					break
				}
				b.WriteByte(c)
			}
			if b.String() != s {
				t.Fatal("forward walk")
			}
			for i := len(s) - 1; i >= 0; i-- {
				c, ok := bc.PrevByte()
				if !ok || c != s[i] {
					t.Fatalf("PrevByte at %d", i)
				}
			}
			p := r.OffsetToPoint(len(s))
			if r.PointToOffset(p, Left) != len(s) || r.PointToOffset(Point{p.Line, p.Col + 5}, Right) != len(s) {
				t.Fatal("EOF point")
			}
			if r.PointToOffset(Point{p.Line + 3, 0}, Left) != len(s) {
				t.Fatal("past last line")
			}
			if r.UTF16ToOffset(1<<40, Right) != len(s) || r.RuneToOffset(1<<40) != len(s) {
				t.Fatal("clip high")
			}
			checkPositions(t, rng, r, s)
		}
	}
}

// Extreme column / offset values must clip, not overflow or panic.
func TestHugeInputs(t *testing.T) {
	r := FromString(strings.Repeat("ab\r\ncd😀\n", 1000))
	maxInt := int(^uint(0) >> 1)
	minInt := -maxInt - 1
	for _, v := range []int{minInt, -1, maxInt, maxInt - 1} {
		for _, b := range []Bias{Left, Right} {
			_ = r.PointToOffset(Point{v, v}, b)
			_ = r.PointToOffset(Point{3, v}, b)
			_ = r.PointUTF16ToOffset(PointUTF16{3, v}, b)
			_ = r.UTF16ToOffset(v, b)
			_ = r.ClipOffset(v, b)
		}
		_ = r.RuneToOffset(v)
	}
}

// 1M single-char inserts at random positions (R5) with multibyte runes.
func TestNoFragmentationMultibyte(t *testing.T) {
	inserts := 1_000_000
	if testing.Short() {
		inserts = 100_000
	}
	rng := newRand(t)
	r := Rope{}
	for i := 0; i < inserts; i++ {
		off := r.ClipOffset(rng.IntN(r.Len()+1), Left)
		txt := []string{"😀", "\r", "\n", "é"}[rng.IntN(4)]
		r = r.Replace(off, off, txt)
	}
	if got, lim := r.t.Len(), (r.Len()+minChunk-1)/minChunk+1; got > lim {
		t.Fatalf("chunks %d > %d", got, lim)
	}
	checkChunks(t, r)
}
