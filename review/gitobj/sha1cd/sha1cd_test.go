package sha1cd

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"math/bits"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func chacha(seed uint64) *rand.ChaCha8 {
	var s [32]byte
	binary.LittleEndian.PutUint64(s[:], seed)
	return rand.NewChaCha8(s)
}

func randBytes(seed uint64, n int) []byte {
	b := make([]byte, n)
	chacha(seed).Read(b)
	return b
}

// writeChunked writes data to h in random pieces.
func writeChunked(h *Hasher, data []byte, r *rand.Rand) {
	for len(data) > 0 {
		n := 1 + r.IntN(200)
		if r.IntN(8) == 0 {
			n = r.IntN(4096)
		}
		n = min(n, len(data))
		h.Write(data[:n])
		data = data[n:]
	}
}

// padMessage returns msg with the SHA-1 padding appended.
func padMessage(msg []byte) []byte {
	p := append([]byte{}, msg...)
	p = append(p, 0x80)
	for len(p)%64 != 56 {
		p = append(p, 0)
	}
	return binary.BigEndian.AppendUint64(p, uint64(len(msg))*8)
}

// ownDigest hashes msg with this package's compression function only.
func ownDigest(msg []byte) (sum [20]byte, ihv [5]uint32) {
	p := padMessage(msg)
	ihv = sha1IV
	var w [80]uint32
	var s58, s65 [5]uint32
	for ; len(p) > 0; p = p[64:] {
		expand(p[:64], &w, 16, 79)
		ihv = compressStates(&ihv, &w, &s58, &s65)
	}
	for i, v := range ihv {
		binary.BigEndian.PutUint32(sum[4*i:], v)
	}
	return sum, ihv
}

// Test 1: the digest is the crypto/sha1 digest, for every chunking.
func TestDigestMatchesStdlib(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	sizes := []int{1 << 16, 1<<16 + 1, 1<<20 - 9, 1<<20 + 55, 1<<20 + 56, 3<<20 + 63}
	for n := 0; n <= 300; n++ {
		sizes = append(sizes, n)
	}
	for _, n := range sizes {
		data := randBytes(uint64(n)+100, n)
		want := sha1.Sum(data)
		got, coll := Sum(data)
		if got != want || coll {
			t.Fatalf("Sum, n=%d: got %x collision=%v, want %x", n, got, coll, want)
		}
		for rep := 0; rep < 3; rep++ {
			h := New()
			writeChunked(h, data, r)
			got, coll := h.Finish()
			if got != want || coll {
				t.Fatalf("Hasher, n=%d: got %x collision=%v, want %x", n, got, coll, want)
			}
		}
	}
}

// Test 2: our compression function, chained from the standard IV over the
// padded message, gives the crypto/sha1 digest.
func TestOwnCompression(t *testing.T) {
	for n := 0; n <= 300; n++ {
		data := randBytes(uint64(n)+7000, n)
		if got, _ := ownDigest(data); got != sha1.Sum(data) {
			t.Fatalf("n=%d: own compression gives %x, crypto/sha1 %x", n, got, sha1.Sum(data))
		}
	}
	big := randBytes(99, 1<<18+17)
	if got, _ := ownDigest(big); got != sha1.Sum(big) {
		t.Fatalf("large input: own compression gives %x", got)
	}
}

// Test 3: recompressing from the saved state before step 58 and before
// step 65 with the unmodified expanded message gives back exactly the
// chaining values before and after the block.
func TestRecompressIdentity(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 500 {
		var blk [64]byte
		for i := range blk {
			blk[i] = byte(r.Uint32())
		}
		var ihv [5]uint32
		for i := range ihv {
			ihv[i] = r.Uint32()
		}
		var w [80]uint32
		expand(blk[:], &w, 16, 79)
		var s58, s65 [5]uint32
		out := compressStates(&ihv, &w, &s58, &s65)
		for _, c := range []struct {
			t     int
			state *[5]uint32
		}{{58, &s58}, {65, &s65}} {
			in2, out2 := recompress(c.t, &w, c.state)
			if in2 != ihv || out2 != out {
				t.Fatalf("recompress from step %d: in %08x out %08x, want in %08x out %08x", c.t, in2, out2, ihv, out)
			}
		}
		// The same from the state before any step t.
		for step := 0; step <= 80; step++ {
			s := ihv
			forward(&s, &w, 0, step)
			in2, out2 := recompress(step, &w, &s)
			if in2 != ihv || out2 != out {
				t.Fatalf("recompress from step %d: in %08x out %08x, want in %08x out %08x", step, in2, out2, ihv, out)
			}
		}
	}
}

// Test 4a: the marshal path is in use with this standard library, and the
// chaining value read from the crypto/sha1 state mid-stream is the true one.
func TestExtractedChainingValue(t *testing.T) {
	if !marshalOK {
		t.Fatal("crypto/sha1 state cannot be read; the slow own-chain fallback would be used for every block")
	}
	r := rand.New(rand.NewPCG(5, 6))
	data := randBytes(42, 64*200)
	h := New()
	if h.ownChain {
		t.Fatal("New chose the own-chain fallback")
	}
	ihv := sha1IV
	var w [80]uint32
	var s58, s65 [5]uint32
	for blocks := 0; blocks < 200; {
		if got := h.chain(); got != ihv {
			t.Fatalf("after %d blocks: extracted %08x, want %08x", blocks, got, ihv)
		}
		n := 1 + r.IntN(5)
		n = min(n, 200-blocks)
		h.Write(data[64*blocks : 64*(blocks+n)])
		for i := blocks; i < blocks+n; i++ {
			expand(data[64*i:64*i+64], &w, 16, 79)
			ihv = compressStates(&ihv, &w, &s58, &s65)
		}
		blocks += n
	}
	// Continuing our own compression from the extracted value over the
	// padding must end in the real digest.
	cv := h.chain()
	expand(padMessage(data)[len(data):], &w, 16, 79)
	cv = compressStates(&cv, &w, &s58, &s65)
	var sum [20]byte
	for i, v := range cv {
		binary.BigEndian.PutUint32(sum[4*i:], v)
	}
	if sum != sha1.Sum(data) {
		t.Fatalf("digest continued from the extracted chaining value: %x, want %x", sum, sha1.Sum(data))
	}
}

// Test 4b: with the mask forced non-zero every block takes the slow path
// (state extraction, own compression, recompression for the forced
// vectors). No collision may be reported on random data and the digest must
// stay right. The same is checked for the own-chain fallback.
func TestForcedSlowPath(t *testing.T) {
	modes := []struct {
		name string
		set  func(h *Hasher)
	}{
		{"all vectors", func(h *Hasher) { h.forceMask = ^uint32(0) }},
		{"one vector", func(h *Hasher) { h.forceMask = 1 << 17 }},
		{"own chain", func(h *Hasher) { h.app, h.ownChain = nil, true }},
		{"own chain, all vectors", func(h *Hasher) { h.app, h.ownChain, h.forceMask = nil, true, ^uint32(0) }},
	}
	r := rand.New(rand.NewPCG(7, 8))
	sizes := []int{1 << 14, 1<<15 + 3}
	for n := 0; n <= 300; n++ {
		sizes = append(sizes, n)
	}
	for _, m := range modes {
		for _, n := range sizes {
			data := randBytes(uint64(n)+500, n)
			h := New()
			m.set(h)
			writeChunked(h, data, r)
			got, coll := h.Finish()
			if got != sha1.Sum(data) || coll {
				t.Fatalf("%s, n=%d: got %x collision=%v, want %x", m.name, n, got, coll, sha1.Sum(data))
			}
		}
	}
}

// The chaining value that check sees before every block, the padding blocks
// included, is the true one. Seen through the output of check for the last
// block, which must be the digest.
func TestSlowPathChainsThroughPadding(t *testing.T) {
	for n := 0; n <= 200; n++ {
		data := randBytes(uint64(n)+900, n)
		_, wantIHV := ownDigest(data)
		p := padMessage(data)
		last := p[len(p)-64:]
		h := New()
		h.forceMask = 1
		h.Write(data)
		// Reproduce what Finish does for the last padding block.
		var w [80]uint32
		in := sha1IV
		var s58, s65 [5]uint32
		for q := p[:len(p)-64]; len(q) > 0; q = q[64:] {
			expand(q[:64], &w, 16, 79)
			in = compressStates(&in, &w, &s58, &s65)
		}
		scan(last, &w)
		if out := h.check(&in, &w, 1); out != wantIHV {
			t.Fatalf("n=%d: check output %08x, want %08x", n, out, wantIHV)
		}
		if sum, coll := h.Finish(); sum != sha1.Sum(data) || coll {
			t.Fatalf("n=%d: Finish %x collision=%v", n, sum, coll)
		}
	}
}

// deriveDM computes the expanded message difference of the disturbance
// vector of the given type, K and b from its definition (Stevens, "New
// collision attacks on SHA-1 based on optimal joint local-collision
// analysis"; Stevens and Shumow, "Speeding up detection of SHA-1 collision
// attacks using unavoidable attack conditions").
//
// A disturbance vector is a sequence DV[-5..79] of words that satisfies the
// SHA-1 message expansion relation. It is fixed by 16 consecutive words:
//
//	type I(K,b):  DV[K..K+14] = 0, DV[K+15] = 1<<b
//	type II(K,b): DV[K+1] = DV[K+3] = rotl(1<<31, b), DV[K+15] = 1<<b, the rest of DV[K..K+15] = 0
//
// and the message difference is
//
//	dm[t] = DV[t] ^ rotl(DV[t-1],5) ^ DV[t-2] ^ rotl(DV[t-3],30) ^ rotl(DV[t-4],30) ^ rotl(DV[t-5],30)
//
// Note on type II: with DV[K+1] = DV[K+3] = 1<<31 for every b, the formula
// reproduces the reference table for the vectors with b = 0 but not for the
// four with b = 2 (II(46,2), II(49,2), II(50,2), II(51,2)). Rotating those
// two bits by b as well, so that II(K,b) is II(K,0) with every word rotated
// left by b, reproduces all 32 rows. The table is the authority.
func deriveDM(dvType, k, b int) (dm [80]uint32) {
	var store [85]uint32
	dv := func(t int) *uint32 { return &store[t+5] }
	switch dvType {
	case 1:
		*dv(k + 15) = 1 << b
	case 2:
		*dv(k + 1) = bits.RotateLeft32(1<<31, b)
		*dv(k + 3) = bits.RotateLeft32(1<<31, b)
		*dv(k + 15) = 1 << b
	default:
		panic("unknown disturbance vector type")
	}
	for t := k + 16; t < 80; t++ {
		*dv(t) = bits.RotateLeft32(*dv(t - 3)^*dv(t - 8)^*dv(t - 14)^*dv(t - 16), 1)
	}
	for t := k - 1; t >= -5; t-- {
		*dv(t) = bits.RotateLeft32(*dv(t + 16), -1) ^ *dv(t + 13) ^ *dv(t + 8) ^ *dv(t + 2)
	}
	for t := 0; t < 80; t++ {
		dm[t] = *dv(t) ^ bits.RotateLeft32(*dv(t - 1), 5) ^ *dv(t - 2) ^
			bits.RotateLeft32(*dv(t - 3), 30) ^ bits.RotateLeft32(*dv(t - 4), 30) ^ bits.RotateLeft32(*dv(t - 5), 30)
	}
	return dm
}

// Test 5: the ported table equals the table derived from the definition,
// and its other fields are consistent.
func TestDVTable(t *testing.T) {
	if len(sha1DVs) != 32 {
		t.Fatalf("%d disturbance vectors, want 32", len(sha1DVs))
	}
	seen := uint32(0)
	for i, dv := range sha1DVs {
		name := fmt.Sprintf("DV %d type %d (%d,%d)", i, dv.dvType, dv.dvK, dv.dvB)
		if dv.maski != 0 || dv.maskb != i {
			t.Errorf("%s: maski=%d maskb=%d", name, dv.maski, dv.maskb)
		}
		seen |= 1 << dv.maskb
		if dv.testt != 58 && dv.testt != 65 {
			t.Errorf("%s: testt=%d has no saved state", name, dv.testt)
		}
		if got := deriveDM(dv.dvType, dv.dvK, dv.dvB); got != dv.dm {
			for j := range got {
				if got[j] != dv.dm[j] {
					t.Errorf("%s: dm[%d] derived %08x, table %08x", name, j, got[j], dv.dm[j])
					break
				}
			}
		}
		// dm is an expanded message difference: it satisfies the expansion.
		for j := 16; j < 80; j++ {
			if dv.dm[j] != bits.RotateLeft32(dv.dm[j-3]^dv.dm[j-8]^dv.dm[j-14]^dv.dm[j-16], 1) {
				t.Errorf("%s: dm does not satisfy the message expansion at %d", name, j)
				break
			}
		}
	}
	if seen != ^uint32(0) {
		t.Errorf("mask bits in use: %08x", seen)
	}
}

// ubcCheck against the C reference. The values below were printed by a C
// program linked with the reference ubc_check.c that runs the same
// generator: 2^18 arrays W, each word a common random word xor noise of
// decreasing density, so that many arrays meet the conditions of some
// vector. Every one of the 32 vectors is hit.
func TestUBCCheckAgainstReference(t *testing.T) {
	const (
		wantNonZero = 8269
		wantFNV     = 0xa29ed8e2
	)
	wantCount := [32]int{24, 14, 15, 19, 2104, 7, 2068, 4, 2091, 5, 504, 1, 518, 1, 91, 2,
		18, 39, 562, 9, 6, 12, 98, 19, 102, 8, 100, 5, 6, 88, 43, 43}
	s := uint32(1)
	next := func() uint32 {
		s ^= s << 13
		s ^= s >> 17
		s ^= s << 5
		return s
	}
	var w [80]uint32
	var count [32]int
	nonZero, fnv := 0, uint32(2166136261)
	for v := 0; v < 1<<18; v++ {
		base := next()
		for i := range w {
			noise := next()
			for k := 0; k < v&7; k++ {
				noise &= next()
			}
			w[i] = base ^ noise
		}
		mask := ubcCheck(&w)
		if mask != 0 {
			nonZero++
		}
		for b := 0; b < 32; b++ {
			if mask>>b&1 != 0 {
				count[b]++
			}
			if b < 4 {
				fnv = (fnv ^ (mask >> (8 * b) & 0xff)) * 16777619
			}
		}
	}
	if count != wantCount {
		t.Errorf("hits per vector:\n got %v\nwant %v", count, wantCount)
	}
	if nonZero != wantNonZero || fnv != wantFNV {
		t.Errorf("nonzero=%d fnv=%#08x, want nonzero=%d fnv=%#08x", nonZero, fnv, wantNonZero, uint32(wantFNV))
	}
}

// scan expands only the words that ubcCheck reads.
func TestScanExpandsEnough(t *testing.T) {
	if ubcMinW < 16 || ubcMaxW > expandScanLast || expandScanLast > 79 {
		t.Fatalf("ubcCheck reads W[%d..%d], scan expands up to W[%d]", ubcMinW, ubcMaxW, expandScanLast)
	}
	blk := randBytes(1, 64)
	var full, part [80]uint32
	for i := range part {
		part[i] = 0xdeadbeef
	}
	expand(blk, &full, 16, 79)
	scan(blk, &part)
	for i := 0; i <= ubcMaxW; i++ {
		if part[i] != full[i] {
			t.Fatalf("W[%d] not expanded by scan", i)
		}
	}
	var h Hasher
	in := sha1IV
	h.check(&in, &part, 0)
	if part != full {
		t.Fatal("check does not complete the expansion")
	}
}

// detect reports a collision exactly when the recompression with a flagged
// vector's difference ends in the block's chaining value. With a table
// whose differences are zero the recompression is the block itself, so a
// set mask bit must report and a clear one must not. With the real table,
// random blocks must not report even with every vector flagged.
func TestDetectDecision(t *testing.T) {
	fake := []dvInfo{{dvType: 1, testt: 58, maskb: 3}, {dvType: 2, testt: 65, maskb: 9}}
	r := rand.New(rand.NewPCG(9, 10))
	for range 200 {
		var blk [64]byte
		for i := range blk {
			blk[i] = byte(r.Uint32())
		}
		ihv := [5]uint32{r.Uint32(), r.Uint32(), r.Uint32(), r.Uint32(), r.Uint32()}
		var w [80]uint32
		expand(blk[:], &w, 16, 79)
		var s58, s65 [5]uint32
		out := compressStates(&ihv, &w, &s58, &s65)
		for mask, want := range map[uint32]bool{1 << 3: true, 1 << 9: true, 1<<3 | 1<<9: true, 0: false, ^uint32(1<<3 | 1<<9): false} {
			if got := detect(&w, mask, &s58, &s65, &out, fake); got != want {
				t.Fatalf("zero-difference table, mask %08x: detect=%v, want %v", mask, got, want)
			}
		}
		if detect(&w, ^uint32(0), &s58, &s65, &out, sha1DVs[:]) {
			t.Fatal("real table: collision reported on a random block")
		}
		// A wrong output chaining value must not match.
		bad := out
		bad[4] ^= 1
		if detect(&w, 1<<3, &s58, &s65, &bad, fake) {
			t.Fatal("detect matched a different chaining value")
		}
	}
}

// Test 6: real collision files, when present.
func TestRealCollisionFiles(t *testing.T) {
	dir := os.Getenv("SHA1CD_VECTORS")
	if dir == "" {
		t.Skip("SHA1CD_VECTORS is not set: the real collision files (shattered-1.pdf, shattered-2.pdf) are not on this machine, so detection of a real attack block is not tested")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	must := map[string]bool{"shattered-1.pdf": false, "shattered-2.pdf": false}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sum, coll := Sum(data)
		t.Logf("%x collision=%-5v %s", sum, coll, e.Name())
		if sum != sha1.Sum(data) {
			t.Errorf("%s: digest differs from crypto/sha1", e.Name())
		}
		h := New()
		writeChunked(h, data, rand.New(rand.NewPCG(11, 12)))
		if s2, c2 := h.Finish(); s2 != sum || c2 != coll {
			t.Errorf("%s: chunked writes give %x collision=%v", e.Name(), s2, c2)
		}
		if _, ok := must[e.Name()]; ok {
			must[e.Name()] = true
			if !coll {
				t.Errorf("%s: collision attack not detected", e.Name())
			}
		}
	}
	for name, found := range must {
		if !found {
			t.Errorf("%s is missing from %s", name, dir)
		}
	}
}

// Test 7: no false positive over 256 MiB of pseudo-random data (16 MiB with
// -short), and the digest stays the crypto/sha1 digest.
func TestNoFalsePositives(t *testing.T) {
	const workers = 4
	perWorker := 64 << 20
	if testing.Short() {
		perWorker = 4 << 20
	}
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for wk := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			src := chacha(uint64(wk) + 1000)
			buf := make([]byte, 1<<20)
			h, std := New(), sha1.New()
			for done := 0; done < perWorker; done += len(buf) {
				src.Read(buf)
				h.Write(buf)
				std.Write(buf)
			}
			sum, coll := h.Finish()
			if coll {
				errs <- fmt.Errorf("worker %d: false positive", wk)
			}
			if !bytes.Equal(sum[:], std.Sum(nil)) {
				errs <- fmt.Errorf("worker %d: digest differs from crypto/sha1", wk)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// How often a random block takes the slow path.
func TestUBCRateOnRandomBlocks(t *testing.T) {
	blocks := 4 << 20
	if testing.Short() {
		blocks = 1 << 18
	}
	src := chacha(77)
	buf := make([]byte, 64<<10)
	var w [80]uint32
	flagged, vectors := 0, 0
	for done := 0; done < blocks; {
		src.Read(buf)
		for p := buf; len(p) > 0; p = p[64:] {
			if mask := scan(p[:64], &w); mask != 0 {
				flagged++
				vectors += bits.OnesCount32(mask)
			}
			done++
		}
	}
	t.Logf("%d of %d random blocks have a non-zero UBC mask (%.4f%%, 1 in %.0f); %d vectors flagged in all",
		flagged, blocks, 100*float64(flagged)/float64(blocks), float64(blocks)/float64(max(flagged, 1)), vectors)
	if flagged*20 > blocks {
		t.Errorf("more than 5%% of random blocks take the slow path")
	}
}

// The fast path does not allocate per block.
func TestWriteDoesNotAllocate(t *testing.T) {
	data := make([]byte, 1<<16) // zero blocks: mask is zero, see below
	var w [80]uint32
	if scan(data[:64], &w) != 0 {
		t.Skip("the all-zero block is flagged")
	}
	h := New()
	if n := testing.AllocsPerRun(20, func() { h.Write(data) }); n != 0 {
		t.Errorf("Write allocates %v times on the fast path", n)
	}
}

var benchData = sync.OnceValue(func() []byte { return randBytes(2024, 64<<20) })

// Test 8.
func BenchmarkSum(b *testing.B) {
	data := benchData()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for b.Loop() {
		if _, coll := Sum(data); coll {
			b.Fatal("false positive")
		}
	}
}

func BenchmarkStdlib(b *testing.B) {
	data := benchData()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for b.Loop() {
		sha1.Sum(data)
	}
}

func BenchmarkSumSmall(b *testing.B) {
	data := benchData()[:300]
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		Sum(data)
	}
}
