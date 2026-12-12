package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// A multi-byte character across byte 8000 must not panic blame's binary
// check (seen in check fast: rope range [8000, 9211) splits a UTF-8
// sequence, from stepBlame).
func TestIsBinaryRopeCutsAtACharacter(t *testing.T) {
	for _, ch := range []string{"é", "日", "𝄞"} { // 2, 3 and 4 bytes: every offset of each across the cut
		for pad := 8000 - len(ch); pad <= 8000; pad++ {
			r := rope.FromString(strings.Repeat("a", pad) + ch + "\n" + strings.Repeat("b", 1200))
			if isBinaryRope(r) {
				t.Fatalf("%q at %d: text read as binary", ch, pad)
			}
		}
	}
}

// keptLine cuts a long line at maxKeptLine bytes; a multi-byte character
// across the cut must not panic.
func TestKeptLineCutsAtACharacter(t *testing.T) {
	for pad := maxKeptLine - 3; pad <= maxKeptLine+1; pad++ {
		line := strings.Repeat("a", pad) + "日本語" + strings.Repeat("b", 50)
		got := keptLine(rope.FromString(line+"\nnext\n"), 0)
		if len(got) > maxKeptLine || !strings.HasPrefix(line, got) || len(got) < maxKeptLine-2 {
			t.Fatalf("pad %d: kept %d bytes %q", pad, len(got), got[max(0, len(got)-8):])
		}
	}
}

// A panic inside blame's step turns blame off and leaves the frame and the
// workspace's panic count alone: blame is decoration.
func TestBlameFaultTurnsBlameOffNotTheFrame(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) { c.Strict = false })
	testBlameStep = func() { panic("blame fault") }
	t.Cleanup(func() { testBlameStep = nil })
	s.frame()
	if n, last := w.Panics(); n != 0 {
		t.Fatalf("the frame caught %d panics (%s); want blame's own guard to take it", n, last)
	}
	if !w.blame.off {
		t.Fatal("blame still on after a fault in it")
	}
	testBlameStep = nil
	s.frame()
}
