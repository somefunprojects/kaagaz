package reviewdoc

import (
	"math/rand/v2"
	"testing"
)

func TestZZParseOncePathDiceDeterminism(t *testing.T) {
	for _, key := range []string{
		"review/reviewdoc/parseonce_test.go",
		"review/ledger/duplicate_decl_test.go",
		"ui/check.go",
		"a.go",
	} {
		r1, pick1, b1 := pathDice(key)
		r2, pick2, b2 := pathDice(key)
		if pick1 != pick2 || b1 != b2 {
			t.Fatalf("%q: pathDice differed across calls: (%v, %d) vs (%v, %d)", key, pick1, b1, pick2, b2)
		}
		if b1 < 0 || b1 >= buckets {
			t.Fatalf("%q: bucket %d out of [0, %d)", key, b1, buckets)
		}
		for step := range 16 {
			if g1, g2 := r1.Uint64(), r2.Uint64(); g1 != g2 {
				t.Fatalf("%q: draw %d differed: %d vs %d", key, step, g1, g2)
			}
		}
	}

	// Hand-computed expectation for "review/reviewdoc/parseonce_test.go":
	// sha256 = 7ed289de7350c2785c96f518bdbc4b4be5c77a42466f591918cbaac1df3ae1c1
	// h[0:8]   LE = 0x78c25073de89d27e
	// h[8:16]  LE = 0x4b4bbcbd18f5965c
	// h[16:24] LE = 0x19596f46427ac7e5 (% 3 == 1 -> pick=false)
	// h[24:32] LE = 0xc1e13adfc1aacb18 (% 72 == 32 -> bucket=32)
	const lit = "review/reviewdoc/parseonce_test.go"
	r, pick, b := pathDice(lit)
	if pick {
		t.Fatalf("%q: pick = true, want false", lit)
	}
	if b != 32 {
		t.Fatalf("%q: bucket = %d, want 32", lit, b)
	}
	wantR := rand.New(rand.NewPCG(0x78c25073de89d27e, 0x4b4bbcbd18f5965c))
	for step := range 4 {
		if got, want := r.Uint64(), wantR.Uint64(); got != want {
			t.Fatalf("%q: Uint64 draw %d = %d, want %d", lit, step, got, want)
		}
	}
	if got, want := r.IntN(30), wantR.IntN(30); got != want {
		t.Fatalf("%q: IntN(30) = %d, want %d", lit, got, want)
	}
}
