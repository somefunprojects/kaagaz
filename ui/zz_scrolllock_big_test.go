//go:build scrolllockprobe

package ui

// Probes of the scroll-lock hunt (run with -tags scrolllockprobe): reviews
// of 30 to 140 synthetic files (past the 64-file cap), Go hunks with removed
// rows, Markdown tables. ProbeBig's 90-file 600x300 case and Diag stop at an
// excerpt that runs to its file's last line: the bug of
// TestZZScrollLockReviewExcerptToFileEnd (zz_scrolllock_endline_test.go).

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// slFile is one file of a synthetic review: old and new bytes.
func slFile(rng *rand.Rand, i int) (rel string, oldB, newB string) {
	if i%7 == 3 { // a Markdown file with a table, changed outside the table
		rel = fmt.Sprintf("docs/d%03d.md", i)
		var o, n strings.Builder
		fmt.Fprintf(&o, "# Doc %d\n\nSome text.\n\n| name | size |\n|---|---|\n", i)
		for r := range 3 + rng.Intn(10) {
			fmt.Fprintf(&o, "| row%d | %d |\n", r, r)
		}
		o.WriteString("\nTail one.\nTail two.\n")
		n.WriteString(strings.Replace(o.String(), "Some text.", "Some changed text.", 1))
		if rng.Intn(2) == 0 {
			n.WriteString("Added at the end.\nAnd more.\n")
		}
		return rel, o.String(), n.String()
	}
	rel = fmt.Sprintf("pkg%02d/f%03d.go", i/25, i)
	var o, n strings.Builder
	fmt.Fprintf(&o, "package pkg%02d\n\nfunc F%03d() int {\n", i/25, i)
	fmt.Fprintf(&n, "package pkg%02d\n\nfunc F%03d() int {\n", i/25, i)
	lines := 10 + rng.Intn(60)
	for l := range lines {
		fmt.Fprintf(&o, "\tv%d := %d\n", l, l)
		switch {
		case rng.Intn(9) == 0: // removed
		case rng.Intn(9) == 0:
			fmt.Fprintf(&n, "\tv%d := %d + 1 // a longer line that may wrap in a narrow pane, words words words words\n", l, l)
		default:
			fmt.Fprintf(&n, "\tv%d := %d\n", l, l)
		}
	}
	o.WriteString("\treturn 0\n}\n")
	n.WriteString("\treturn 0\n}\n")
	return rel, o.String(), n.String()
}

func newSLBig(t *testing.T, seed int64, nFiles int, size port.Point) *slPane {
	rng := rand.New(rand.NewSource(seed))
	return newSLReview(t, size, func(i int) (string, string, string) { return slFile(rng, i) }, nFiles)
}

func TestZZScrollLockProbeBig(t *testing.T) {
	for _, tc := range []struct {
		n    int
		size port.Point
		step float32
	}{
		{30, port.Point{X: 1100, Y: 500}, 20},
		{90, port.Point{X: 1100, Y: 500}, 20},
		{90, port.Point{X: 600, Y: 300}, 7},
		{140, port.Point{X: 900, Y: 700}, 40},
	} {
		t.Run(fmt.Sprintf("%d/%vx%v/%v", tc.n, tc.size.X, tc.size.Y, tc.step), func(t *testing.T) {
			p := newSLBig(t, int64(tc.n), tc.n, tc.size)
			p.toEnd("fresh", tc.step)
			p.toTop()
			// tick as he reads, top to bottom
			heads := p.w.codeHeads()
			for k := 1; k <= len(heads); k++ {
				var hist []string
				for range 5000 {
					if _, ok := p.w.CodeMarkPoint(k); ok {
						break
					}
					hist = append(hist, p.state())
					p.wheel(tc.step)
					if n := len(hist); n > 4 && hist[n-1] == p.state() && hist[n-2] == hist[n-1] && hist[n-3] == hist[n-1] {
						break
					}
				}
				pt, ok := p.w.CodeMarkPoint(k)
				if !ok {
					t.Fatalf("item %d of %d: its mark never came into view (top %s, atEnd %v)\n%s", k, len(heads), p.state(), p.atEnd(), strings.Join(p.list().Dump(), "\n"))
				}
				p.click(pt)
				if k%10 == 0 || k == len(heads) {
					p.toEnd(fmt.Sprintf("after ticking item %d", k), tc.step)
					p.toTop()
				}
			}
		})
	}
}

func TestZZScrollLockDiag(t *testing.T) {
	p := newSLBig(t, 90, 90, port.Point{X: 600, Y: 300})
	var prev string
	same := 0
	for i := range 4000 {
		if p.atEnd() {
			t.Fatalf("reached the end at wheel %d", i)
		}
		before := p.visDump()
		p.wheel(7)
		now := p.visDump()
		if now == before {
			same++
			if same == 1 {
				prev = before
			}
			if same >= 3 {
				t.Fatalf("stuck at wheel %d; before the first still wheel:\n%s\nnow:\n%s\nDump:\n%s", i, prev, now, strings.Join(p.list().Dump(), "\n"))
			}
		} else {
			same = 0
		}
	}
}
