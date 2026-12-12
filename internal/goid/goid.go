// Package goid gives the calling goroutine's number cheaply: a few
// nanoseconds where runtime.Stack takes one to ten microseconds (more on a
// deep stack), with no allocation.
//
// On arm64 and amd64 with the gc compiler it reads the number from the
// runtime's goroutine record (its address from a two-instruction assembly
// function). The field's place is not taken on trust from one Go version: at
// start-up it is found by matching the record against runtime.Stack's number
// in several goroutines, and only a place that matches in all of them, and is
// the only one that does, is used. Anywhere else, or if no single place
// matches, ID falls back to runtime.Stack (slow, still right). The test
// compares ID with runtime.Stack on many goroutines.
package goid

import (
	"bytes"
	"runtime"
	"unsafe"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// scanWords bounds the search: the number sits well inside the first 32
// words of the record in every Go version since 1.5 (152 bytes in 1.26).
const scanWords = 32

// offset is the number's byte offset in the goroutine record, or -1 when
// unknown (slow path). Set once in init, before any other goroutine of the
// program can call ID.
var offset = calibrate()

// ID is the calling goroutine's number: the one runtime.Stack prints.
func ID() uint64 {
	if offset >= 0 {
		if g := getg(); g != nil {
			return *(*uint64)(unsafe.Add(g, offset))
		}
	}
	return Slow()
}

// Fast reports whether ID reads the record (false: runtime.Stack each call).
func Fast() bool { return offset >= 0 }

// Slow is the calling goroutine's number from runtime.Stack's header.
func Slow() uint64 {
	var buf [64]byte
	b := buf[:runtime.Stack(buf[:], false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + uint64(c-'0')
	}
	return n
}

// candidates are the offsets in the calling goroutine's record that hold its
// number.
func candidates() []int {
	g := getg()
	if g == nil {
		return nil
	}
	id := Slow()
	if id == 0 {
		return nil
	}
	var out []int
	for i := range scanWords {
		if *(*uint64)(unsafe.Add(g, i*8)) == id {
			out = append(out, i*8)
		}
	}
	return out
}

func calibrate() int {
	if !asmGetg {
		return -1
	}
	common := candidates()
	// Goroutines started here have numbers no other field of theirs holds by
	// chance (their parent's number, a status, a small count differ).
	const others = 4
	for range others {
		ch := make(chan []int, 2)                               // room for both sends: the first received is the answer
		safego.Go("goid: calibrating", safego.Unowned, func() { // R100: no bare go in what embed reaches
			defer func() { ch <- nil }() // a panic: no candidates (the slow path)
			ch <- candidates()
		})
		common = intersect(common, <-ch)
	}
	if len(common) != 1 {
		return -1
	}
	return common[0]
}

func intersect(a, b []int) []int {
	var out []int
	for _, x := range a {
		for _, y := range b {
			if x == y {
				out = append(out, x)
				break
			}
		}
	}
	return out
}
