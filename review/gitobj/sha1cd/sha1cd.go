// The collision detection in this file is a port to Go of the detection logic
// of sha1dc (sha1collisiondetection) as vendored in libgit2
// (src/util/hash/sha1dc/sha1.c): sha1_process, sha1_compression_states and
// sha1recompress_fast_58/65. The original notice follows.
//
// Copyright 2017 Marc Stevens <marc@marc-stevens.nl>, Dan Shumow (danshu@microsoft.com)
// Distributed under the MIT Software License.
// See accompanying file LICENSE.txt or copy at
// https://opensource.org/licenses/MIT

// Package sha1cd computes SHA-1 and detects the known SHA-1 collision attacks
// (SHAttered, Shambles) with the method of Stevens and Shumow ("sha1dc"),
// the same method git uses when it verifies object ids.
//
// The digest itself comes from crypto/sha1. Alongside, every 64-byte block
// (the padding blocks included) gets the cheap "unavoidable bit conditions"
// check on its expanded message words. Only when that check flags a
// disturbance vector, which is rare, the block is compressed again here with
// the working state captured before steps 58 and 65, and for each flagged
// vector the block is recompressed with the vector's message difference. A
// block is reported as part of a collision attack when the recompression
// ends in the same chaining value as the real block.
//
// On detection only the collision flag is set. The digest returned is always
// the plain SHA-1; the "safe hash" output change of sha1dc is not
// implemented, and neither is its reduced-round detection mode.
//
// Known validation gap: no real collision file (shattered-1.pdf,
// shattered-2.pdf) was available when this package was written, so the
// positive path has not been run against a real attack block. The tests
// prove the parts separately: the condition check against the C reference,
// the table against the definition of the disturbance vectors, and the
// compression and recompression code against crypto/sha1. Set
// SHA1CD_VECTORS to a directory holding the two files to run the missing
// test.
package sha1cd

import (
	"crypto/sha1"
	"encoding"
	"encoding/binary"
	"hash"
	"math/bits"
)

const (
	blockSize = 64

	// Layout of the marshalled crypto/sha1 state: magic, h[0..4] big-endian,
	// the 64-byte partial block, the total length in bytes (big-endian).
	stdMagic       = "sha\x01"
	stdMarshalSize = len(stdMagic) + 5*4 + blockSize + 8
)

// sha1IV is the SHA-1 initial chaining value.
var sha1IV = [5]uint32{0x67452301, 0xEFCDAB89, 0x98BADCFE, 0x10325476, 0xC3D2E1F0}

// marshalOK reports whether the chaining value can be read from the
// crypto/sha1 state. It is decided once, by probing a real state.
var marshalOK = probeMarshal()

// probeMarshal hashes one block with crypto/sha1, reads the chaining value
// back from the marshalled state and compares it with our own compression
// of the same block.
func probeMarshal() bool {
	std := sha1.New()
	app, ok := std.(encoding.BinaryAppender)
	if !ok {
		return false
	}
	var store [stdMarshalSize]byte
	var blk [blockSize]byte
	for i := range blk {
		blk[i] = byte(i*7 + 1)
	}
	if got, ok := extractIHV(app, 0, &store); !ok || got != sha1IV {
		return false
	}
	std.Write(blk[:])
	var w [80]uint32
	expand(blk[:], &w, 16, 79)
	var s58, s65 [5]uint32
	want := compressStates(&sha1IV, &w, &s58, &s65)
	got, ok := extractIHV(app, blockSize, &store)
	return ok && got == want
}

// extractIHV reads the chaining value from a crypto/sha1 state that has
// been fed exactly written bytes, a multiple of the block size. store is
// scratch space for the marshalled state.
func extractIHV(app encoding.BinaryAppender, written uint64, store *[stdMarshalSize]byte) (ihv [5]uint32, ok bool) {
	b, err := app.AppendBinary(store[:0])
	if err != nil || len(b) != stdMarshalSize || string(b[:len(stdMagic)]) != stdMagic {
		return ihv, false
	}
	if binary.BigEndian.Uint64(b[stdMarshalSize-8:]) != written {
		return ihv, false
	}
	for i := range ihv {
		ihv[i] = binary.BigEndian.Uint32(b[len(stdMagic)+4*i:])
	}
	return ihv, true
}

// Hasher computes SHA-1 with collision detection over a stream.
type Hasher struct {
	std hash.Hash               // crypto/sha1; receives whole blocks until Finish
	app encoding.BinaryAppender // std, when its state can be marshalled

	buf   [blockSize]byte // partial block
	nbuf  int
	total uint64 // bytes written by the caller
	fed   uint64 // bytes given to std

	// ownChain is set when the chaining value cannot be read from std. Then
	// every block is also compressed here and ihv is the chaining value
	// after the blocks seen so far.
	ownChain bool
	ihv      [5]uint32

	collision bool
	scratch   [stdMarshalSize]byte // for the marshalled state of std

	// forceMask is a test hook: it is or-ed into the mask of every block.
	forceMask uint32
}

// New returns a Hasher ready for Write.
func New() *Hasher {
	h := &Hasher{std: sha1.New(), ihv: sha1IV}
	if marshalOK {
		h.app, _ = h.std.(encoding.BinaryAppender)
	}
	h.ownChain = h.app == nil
	return h
}

// Sum returns the SHA-1 of data and whether a block of a known collision attack was detected.
func Sum(data []byte) (sum [20]byte, collision bool) {
	h := New()
	h.Write(data)
	return h.Finish()
}

// Write adds p to the hash. It never fails.
func (h *Hasher) Write(p []byte) (int, error) {
	n := len(p)
	h.total += uint64(n)
	var w [80]uint32
	if h.nbuf > 0 {
		c := copy(h.buf[h.nbuf:], p)
		h.nbuf += c
		p = p[c:]
		if h.nbuf < blockSize {
			return n, nil
		}
		h.block(h.buf[:], &w)
		h.feed(h.buf[:])
		h.nbuf = 0
	}
	// Whole blocks are checked in place and given to std in runs as long as
	// possible. A run is cut before a flagged block, because the chaining
	// value before that block is read from std.
	run := 0
	for len(p)-run >= blockSize {
		blk := p[run : run+blockSize]
		if mask := scan(blk, &w) | h.forceMask; mask != 0 || h.ownChain {
			h.feed(p[:run])
			p = p[run:]
			run = 0
			h.inspect(&w, mask)
		}
		run += blockSize
	}
	h.feed(p[:run])
	h.nbuf = copy(h.buf[:], p[run:])
	return n, nil
}

// Finish returns the digest and whether any block (including the padding
// blocks) triggered detection. Call once.
func (h *Hasher) Finish() (sum [20]byte, collision bool) {
	// The padding blocks: the buffered tail, 0x80, zeros, and the length in
	// bits as a 64-bit big-endian number.
	var pad [2 * blockSize]byte
	n := copy(pad[:], h.buf[:h.nbuf])
	pad[n] = 0x80
	padLen := blockSize
	if n >= blockSize-8 {
		padLen = 2 * blockSize
	}
	binary.BigEndian.PutUint64(pad[padLen-8:], h.total<<3)

	// std holds the state before the first padding block. The chaining
	// value before the second one is the output of our own compression of
	// the first.
	var w [80]uint32
	m0 := scan(pad[:blockSize], &w) | h.forceMask
	m1 := uint32(0)
	if padLen == 2*blockSize {
		m1 = scan(pad[blockSize:], &w) | h.forceMask
	}
	if m0|m1 != 0 || h.ownChain {
		ihv := h.chain()
		scan(pad[:blockSize], &w)
		ihv = h.check(&ihv, &w, m0)
		if m1 != 0 {
			scan(pad[blockSize:], &w)
			h.check(&ihv, &w, m1)
		}
	}

	h.std.Write(h.buf[:h.nbuf])
	h.std.Sum(sum[:0])
	return sum, h.collision
}

// feed gives whole blocks to std.
func (h *Hasher) feed(p []byte) {
	if len(p) == 0 {
		return
	}
	h.std.Write(p)
	h.fed += uint64(len(p))
}

// block checks one block that std has not received yet.
func (h *Hasher) block(blk []byte, w *[80]uint32) {
	if mask := scan(blk, w) | h.forceMask; mask != 0 || h.ownChain {
		h.inspect(w, mask)
	}
}

// inspect runs the full check on the block whose words w[0..expandScanLast] are
// expanded, and that comes right after everything std has received.
func (h *Hasher) inspect(w *[80]uint32, mask uint32) {
	in := h.chain()
	out := h.check(&in, w, mask)
	if h.ownChain {
		h.ihv = out
	}
}

// chain returns the chaining value after the blocks processed so far.
func (h *Hasher) chain() [5]uint32 {
	if h.ownChain {
		return h.ihv
	}
	ihv, ok := extractIHV(h.app, h.fed, &h.scratch)
	if !ok {
		// probeMarshal proved the layout on this very implementation.
		panic("sha1cd: crypto/sha1 state changed its marshalled form")
	}
	return ihv
}

// check compresses the block (w[0..expandScanLast] already expanded) from the
// chaining value in, runs the recompression check for the vectors in mask,
// and returns the chaining value after the block.
func (h *Hasher) check(in *[5]uint32, w *[80]uint32, mask uint32) (out [5]uint32) {
	expand(nil, w, expandScanLast+1, 79)
	var s58, s65 [5]uint32
	out = compressStates(in, w, &s58, &s65)
	if mask != 0 && detect(w, mask, &s58, &s65, &out, sha1DVs[:]) {
		h.collision = true
	}
	return out
}

// detect is the decision of sha1_process in the reference: for each
// disturbance vector whose bit is set in mask, the block is recompressed
// with the vector's message difference from the working state saved before
// step testt. The block belongs to a collision attack when that ends in the
// same chaining value as the block itself.
func detect(w *[80]uint32, mask uint32, s58, s65, out *[5]uint32, dvs []dvInfo) bool {
	var m2 [80]uint32
	for i := range dvs {
		dv := &dvs[i]
		if mask&(1<<uint(dv.maskb)) == 0 {
			continue
		}
		for j := range m2 {
			m2[j] = w[j] ^ dv.dm[j]
		}
		var state *[5]uint32
		switch dv.testt {
		case 58:
			state = s58
		case 65:
			state = s65
		default:
			panic("sha1cd: disturbance vector with an unsaved test step")
		}
		if _, out2 := recompress(dv.testt, &m2, state); out2 == *out {
			return true
		}
	}
	return false
}

// scan expands the words of blk that the condition check reads and returns
// the mask of disturbance vectors whose conditions hold.
func scan(blk []byte, w *[80]uint32) uint32 {
	expandScan(blk, w)
	return ubcCheck(w)
}

// expand loads w[0..15] from blk when blk is not nil, and computes
// w[from..to] by the SHA-1 message expansion.
func expand(blk []byte, w *[80]uint32, from, to int) {
	if blk != nil {
		_ = blk[blockSize-1]
		for i := 0; i < 16; i++ {
			w[i] = binary.BigEndian.Uint32(blk[4*i:])
		}
	}
	for i := from; i <= to; i++ {
		w[i] = bits.RotateLeft32(w[i-3]^w[i-8]^w[i-14]^w[i-16], 1)
	}
}

const (
	k1 = 0x5A827999
	k2 = 0x6ED9EBA1
	k3 = 0x8F1BBCDC
	k4 = 0xCA62C1D6
)

// forward does SHA-1 steps from..to-1 on the working state s = (a, b, c, d, e).
func forward(s *[5]uint32, w *[80]uint32, from, to int) {
	a, b, c, d, e := s[0], s[1], s[2], s[3], s[4]
	t := from
	for ; t < to && t < 20; t++ {
		x := bits.RotateLeft32(a, 5) + (d ^ (b & (c ^ d))) + e + k1 + w[t]
		a, b, c, d, e = x, a, bits.RotateLeft32(b, 30), c, d
	}
	for ; t < to && t < 40; t++ {
		x := bits.RotateLeft32(a, 5) + (b ^ c ^ d) + e + k2 + w[t]
		a, b, c, d, e = x, a, bits.RotateLeft32(b, 30), c, d
	}
	for ; t < to && t < 60; t++ {
		x := bits.RotateLeft32(a, 5) + ((b & c) | (d & (b ^ c))) + e + k3 + w[t]
		a, b, c, d, e = x, a, bits.RotateLeft32(b, 30), c, d
	}
	for ; t < to && t < 80; t++ {
		x := bits.RotateLeft32(a, 5) + (b ^ c ^ d) + e + k4 + w[t]
		a, b, c, d, e = x, a, bits.RotateLeft32(b, 30), c, d
	}
	s[0], s[1], s[2], s[3], s[4] = a, b, c, d, e
}

// backward undoes SHA-1 steps from-1 down to 0: s is the working state
// before step from and becomes the state before step 0. Undoing a step
// takes (a, b, c, d, e) to (b, rotr30(c), d, e, x) where x is a minus
// everything the step added to the old e.
func backward(s *[5]uint32, w *[80]uint32, from int) {
	a, b, c, d, e := s[0], s[1], s[2], s[3], s[4]
	t := min(from, 80) - 1
	for ; t >= 60; t-- {
		a, b, c, d, e = b, bits.RotateLeft32(c, -30), d, e, a
		e -= bits.RotateLeft32(a, 5) + (b ^ c ^ d) + k4 + w[t]
	}
	for ; t >= 40; t-- {
		a, b, c, d, e = b, bits.RotateLeft32(c, -30), d, e, a
		e -= bits.RotateLeft32(a, 5) + ((b & c) | (d & (b ^ c))) + k3 + w[t]
	}
	for ; t >= 20; t-- {
		a, b, c, d, e = b, bits.RotateLeft32(c, -30), d, e, a
		e -= bits.RotateLeft32(a, 5) + (b ^ c ^ d) + k2 + w[t]
	}
	for ; t >= 0; t-- {
		a, b, c, d, e = b, bits.RotateLeft32(c, -30), d, e, a
		e -= bits.RotateLeft32(a, 5) + (d ^ (b & (c ^ d))) + k1 + w[t]
	}
	s[0], s[1], s[2], s[3], s[4] = a, b, c, d, e
}

// compressStates is the SHA-1 compression function over the expanded
// message w. It returns the new chaining value and stores the working
// states before steps 58 and 65.
func compressStates(ihv *[5]uint32, w *[80]uint32, s58, s65 *[5]uint32) (out [5]uint32) {
	s := *ihv
	forward(&s, w, 0, 58)
	*s58 = s
	forward(&s, w, 58, 65)
	*s65 = s
	forward(&s, w, 65, 80)
	for i := range out {
		out[i] = ihv[i] + s[i]
	}
	return out
}

// recompress is sha1recompress_fast_t of the reference. state is the
// working state before step t under the expanded message w. Running the
// steps below t backwards gives the chaining value in that leads to this
// state, and running the steps from t on forwards gives the chaining value
// out after the block.
func recompress(t int, w *[80]uint32, state *[5]uint32) (in, out [5]uint32) {
	in = *state
	backward(&in, w, t)
	s := *state
	forward(&s, w, t, 80)
	for i := range out {
		out[i] = in[i] + s[i]
	}
	return in, out
}
