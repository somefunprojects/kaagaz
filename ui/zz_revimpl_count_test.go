package ui

// Reviewer (rev-nav-impl): two implementations on one line are one excerpt;
// when that excerpt's bind refuses, the painted line must count both, as
// references do (defExcerpts counts on[i] for LookRefs only).

import (
	"strings"
	"testing"
)

func TestZZRevImplTwoOnOneLineRefusedAtBindCountsBoth(t *testing.T) {
	files := implFiles()
	files["d.go"] = "package a\n\ntype (A struct{}; B struct{})\n"
	r := newRefsRig(t, files)
	a := r.run(CmdImplementations, "Shape")
	stale := [32]byte{1} // the bytes gopls counted in are not the file's now
	h1, h2 := hit("d.go", 3, 7), hit("d.go", 3, 19)
	h1.Disk, h2.Disk = stale, stale
	a.answer <- goplsHits(h1, h2, implSq)
	r.settle()
	msg := r.w.Message()
	// one shown (b.go), two refused: never "2 implementations" with one not shown
	if !strings.HasPrefix(msg, "1 implementation of Shape") || !strings.Contains(msg, "2 not shown: changed") {
		t.Fatalf("%q", msg)
	}
}
