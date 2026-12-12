package diffcore

import (
	"bytes"
	"context"
	"math"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

func fuzzSeeds(f *testing.F, add func(a, b []byte)) {
	seeds := [][2]string{
		{"", ""},
		{"", "\n"},
		{"a\r\nb\r\n", "a\nb\n"},
		{"a\rb\rc", "a\r\nb\nc\r"},
		{"x\n", bytetext.UTF8BOM + "x\n"},
		{"\x00\xff\xfe\n", "\x00\xff\n\xfe"},
		{"a\nb\nc\n", "c\nb\na\n"},
		{"func f() {\n\treturn\n}\n", "func f() {\n    return\n}\n\nfunc g() {}\n"},
		{string(bytes.Repeat([]byte("x\n"), 200)), string(bytes.Repeat([]byte("x\n"), 190)) + "y\n"},
	}
	for _, s := range seeds {
		add([]byte(s[0]), []byte(s[1]))
	}
	for _, n := range []int{10, 100} { // histogram hands over to Myers at 100
		a, b := frequentOnly(n)
		add(a, b)
	}
	g := newGen(99)
	for range 20 {
		a, b := g.pair(30)
		add(a, b)
	}
}

// FuzzDiff checks the round-trip law and I1-I4 on arbitrary bytes, under an
// arbitrary work budget (I11). cost == 0 means unbounded. Bits of mode pick
// the algorithm and whether to compute inner edits; bits 2 and 3 damage the
// refined and the plain result, so the fallbacks are fuzzed too.
func FuzzDiff(f *testing.F) {
	fuzzSeeds(f, func(a, b []byte) {
		f.Add(a, b, uint16(0), uint8(0))
		f.Add(a, b, uint16(3), uint8(1))
		f.Add(a, b, uint16(0), uint8(4))
		f.Add(a, b, uint16(0), uint8(12))
	})
	f.Fuzz(func(t *testing.T, a, b []byte, cost uint16, mode uint8) {
		o := Options{MaxCost: int64(cost), Algorithm: Algorithm(mode & 1)}
		if mode&2 != 0 {
			o.InnerMaxBytes = -1
		}
		if mode&12 == 0 {
			checkDiff(t, a, b, o)
			return
		}
		testHookCorrupt = func(stage string, r *Result) {
			if len(r.Hunks) > 0 && (stage == "refined" || stage == "plain" && mode&8 != 0) {
				r.Hunks[0].BaseOff++
			}
		}
		defer func() { testHookCorrupt = nil }()
		ta, tb := bytetext.New(a), bytetext.New(b)
		r, err := Diff(context.Background(), ta, tb, o)
		if err != nil {
			t.Fatal(err)
		}
		if err := Verify(ta, tb, r); err != nil {
			t.Fatalf("fallback result does not verify: %v", err)
		}
	})
}

// FuzzInner checks the inner diff directly on arbitrary byte strings: its
// edits must be well-formed and must turn old into new (I4).
func FuzzInner(f *testing.F) {
	fuzzSeeds(f, func(a, b []byte) { f.Add(a, b) })
	f.Fuzz(func(t *testing.T, old, new []byte) {
		if len(old) == 0 || len(new) == 0 {
			return // inner edits apply to modifications only
		}
		var d innerDiffer
		h := Hunk{Old: old, New: new}
		h.Inner = d.diff(old, new, newBudget(t.Context(), Options{}))
		if h.Inner == nil {
			// Allowed only when the step budget ran out, which small
			// inputs cannot cause.
			if !bytes.Equal(old, new) && len(old)+len(new) < 1000 {
				t.Fatalf("no inner edits for small different inputs %q, %q", old, new)
			}
			return
		}
		if err := checkInner(h); err != nil {
			t.Fatalf("checkInner: %v\nold: %q\nnew: %q\nedits: %v", err, old, new, h.Inner)
		}
		if got := applyInner(h); !bytes.Equal(got, new) {
			t.Fatalf("applying inner edits gives %q, want %q", got, new)
		}
		if inv := Invert([]Hunk{h})[0]; !bytes.Equal(applyInner(inv), old) {
			t.Fatalf("applying inverted inner edits does not give old")
		}
	})
}

// FuzzApplyVerify feeds Apply, Invert and Verify arbitrary hunks, built from
// fuzz bytes with extreme offsets, ranges and inner edits. None of them may
// panic, and whatever Verify accepts must really be an exact diff.
func FuzzApplyVerify(f *testing.F) {
	f.Add([]byte("a\nb\n"), []byte("a\nc\n"), []byte{2, 3, 4, 5, 6, 7, 2, 3, 2, 3, 1, 1})
	f.Add([]byte("abc"), []byte(""), []byte{0, 0, 0, 0, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, a, b, spec []byte) {
		next := func() int {
			if len(spec) == 0 {
				return 0
			}
			c := spec[0]
			spec = spec[1:]
			switch c {
			case 255:
				return math.MaxInt
			case 254:
				return math.MinInt
			case 253:
				return -1
			}
			return int(c % 16)
		}
		sub := func(s []byte) []byte {
			i, j := next(), next()
			if i < 0 || j < i || j > len(s) {
				return []byte("x\n")
			}
			return s[i:j]
		}
		var hs []Hunk
		for len(spec) > 0 && len(hs) < 8 {
			h := Hunk{
				Base:      bytetext.LineRange{Start: next(), End: next()},
				Target:    bytetext.LineRange{Start: next(), End: next()},
				BaseOff:   next(),
				TargetOff: next(),
				Old:       sub(a),
				New:       sub(b),
			}
			for range next() % 3 {
				h.Inner = append(h.Inner, InnerEdit{
					Base:   bytetext.ByteRange{Start: next(), End: next()},
					Target: bytetext.ByteRange{Start: next(), End: next()},
				})
			}
			hs = append(hs, h)
		}
		got, applyErr := Apply(a, hs)
		Invert(hs)
		ta, tb := bytetext.New(a), bytetext.New(b)
		if Verify(ta, tb, Result{Hunks: hs}) != nil {
			return
		}
		if applyErr != nil || !bytes.Equal(got, b) {
			t.Fatalf("Verify accepted hunks that do not turn a into b: %v", hs)
		}
		if back, err := Apply(b, Invert(hs)); err != nil || !bytes.Equal(back, a) {
			t.Fatalf("Verify accepted hunks that do not invert: %v", hs)
		}
	})
}
