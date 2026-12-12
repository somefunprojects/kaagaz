package diffcore

import (
	"bytes"
	"context"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

var structVocab = []string{"}", "", "\t}", "{", "x", "return nil", "  if err != nil {", "\treturn err", "foo(a, b)", "foo(a,b)",
	"// comment", "é", "\xff", "a\xe2\x82", "€uro", "‮", " ", "\t", "end", "x := 1", "x := 2"}
var structEOL = []string{"\n", "\n", "\n", "\r\n", "\r", ""}

// structuredPair builds structured pairs from a seed: repeated lines, near-duplicate
// blocks, long common prefixes/suffixes, alternating patterns, threshold sizes.
func structuredPair(seed uint64, knobs uint8) (a, b []byte) {
	r := rand.New(rand.NewPCG(seed, seed*31+7))
	sizes := []int{0, 1, 2, 3, 63, 64, 65, 66, 99, 100, 101, 129, 200}
	eolStyle := r.IntN(len(structEOL))
	mkline := func() []byte {
		s := structVocab[r.IntN(len(structVocab))]
		if r.IntN(4) == 0 {
			s = s + string(rune('a'+r.IntN(26)))
		}
		e := structEOL[eolStyle]
		if r.IntN(10) == 0 {
			e = structEOL[r.IntN(len(structEOL)-1)]
		}
		if e == "" {
			e = "\n"
		}
		return []byte(s + e)
	}
	var lines [][]byte
	n := sizes[r.IntN(len(sizes))] + r.IntN(4)
	switch knobs % 4 {
	case 0: // alternating pattern
		p := []([]byte){mkline(), mkline(), mkline()}[:1+r.IntN(3)]
		for i := 0; i < n; i++ {
			lines = append(lines, p[i%len(p)])
		}
	case 1: // near-duplicate blocks
		blk := [][]byte{mkline(), mkline(), mkline(), mkline()}
		for i := 0; i < n/4+1; i++ {
			for _, l := range blk {
				if r.IntN(8) == 0 {
					l = mkline()
				}
				lines = append(lines, l)
			}
		}
	default:
		for i := 0; i < n; i++ {
			lines = append(lines, mkline())
		}
	}
	tgt := append([][]byte(nil), lines...)
	for k := r.IntN(6); k >= 0; k-- {
		if len(tgt) == 0 {
			tgt = append(tgt, mkline())
			continue
		}
		i := r.IntN(len(tgt))
		switch r.IntN(9) {
		case 0:
			tgt = append(tgt[:i], tgt[min(len(tgt), i+1+r.IntN(5)):]...)
		case 1:
			ins := [][]byte{}
			for j := r.IntN(5); j >= 0; j-- {
				ins = append(ins, mkline())
			}
			tgt = append(tgt[:i], append(ins, tgt[i:]...)...)
		case 2: // duplicate a block
			j := min(len(tgt), i+1+r.IntN(8))
			blk := append([][]byte(nil), tgt[i:j]...)
			tgt = append(tgt[:j], append(blk, tgt[j:]...)...)
		case 3: // reindent
			tgt[i] = append([]byte("    "), tgt[i]...)
		case 4: // EOL flip
			l := bytetext.TrimEOL(tgt[i])
			tgt[i] = append(append([]byte(nil), l...), structEOL[r.IntN(3)+2-r.IntN(2)]...)
			if len(tgt[i]) == len(l) {
				tgt[i] = append(tgt[i], '\n')
			}
		case 5: // in-line byte edit, possibly invalid utf8
			l := append([]byte(nil), tgt[i]...)
			p := r.IntN(len(l) + 1)
			l = append(l[:p], append([]byte{[]byte("\xe2\x82\xac_ (,\x80")[r.IntN(8)]}, l[p:]...)...)
			tgt[i] = l
		case 6: // move block
			j := min(len(tgt), i+1+r.IntN(5))
			blk := append([][]byte(nil), tgt[i:j]...)
			rest := append(append([][]byte(nil), tgt[:i]...), tgt[j:]...)
			p := r.IntN(len(rest) + 1)
			tgt = append(rest[:p], append(blk, rest[p:]...)...)
		case 7:
			tgt[i] = mkline()
		case 8:
			tgt[i] = []byte("x\n")
		}
	}
	a, b = bytes.Join(lines, nil), bytes.Join(tgt, nil)
	if knobs&8 != 0 {
		b = append([]byte(bytetext.UTF8BOM), b...)
	}
	if knobs&16 != 0 && len(b) > 0 {
		b = bytes.TrimRight(b, "\r\n")
	}
	if knobs&32 != 0 {
		a, b = b, a
	}
	if knobs&64 != 0 { // long common prefix/suffix
		pre := bytes.Repeat([]byte("same\n"), 70)
		a = append(append(append([]byte(nil), pre...), a...), pre...)
		b = append(append(append([]byte(nil), pre...), b...), pre...)
	}
	return a, b
}

// checkStructured runs checkDiff and also requires determinism.
func checkStructured(t *testing.T, a, b []byte, o Options) {
	t.Helper()
	r := checkDiff(t, a, b, o)
	if o.MaxCost == 0 && o.Deadline == 0 && r.Precision != Exact {
		t.Fatalf("unbounded diff is coarse")
	}
	r2, _ := Diff(context.Background(), bytetext.New(a), bytetext.New(b), o)
	if !reflect.DeepEqual(r, r2) {
		t.Fatalf("two runs differ")
	}
}

func TestStructuredSweep(t *testing.T) {
	n := uint64(20000)
	if testing.Short() {
		n = 2000
	}
	for s := range n {
		a, b := structuredPair(s, uint8(s*13))
		checkStructured(t, a, b, Options{})
		checkStructured(t, a, b, Options{Algorithm: Myers})
		checkStructured(t, a, b, Options{MaxCost: int64(s%500) + 1})
	}
}

func FuzzStructured(f *testing.F) {
	for i := range 64 {
		f.Add(uint64(i), uint8(i*37), uint16(0), uint8(i))
	}
	f.Fuzz(func(t *testing.T, seed uint64, knobs uint8, cost uint16, mode uint8) {
		a, b := structuredPair(seed, knobs)
		o := Options{Algorithm: Algorithm(mode & 1)}
		if mode&2 != 0 {
			o.MaxCost = int64(cost) + 1
		}
		if mode&4 != 0 {
			o.InnerMaxBytes = int(cost%64) + 1
		}
		checkStructured(t, a, b, o)
	})
}
