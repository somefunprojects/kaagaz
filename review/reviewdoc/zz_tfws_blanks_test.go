package reviewdoc

import (
	"fmt"
	"testing"
)

// tf-review-ws: which blanks of a line hunk a drawer shows visibly.
func TestTFWSShownBlanks(t *testing.T) {
	cases := []struct {
		old, new       string
		blankOnly      bool
		wantOld, wantN string
	}{
		{"", "\t\n", true, "[]", "[[0 1]]"},
		{"", "    \n", true, "[]", "[[0 4]]"},
		{"", "\n", true, "[]", "[]"},
		{"\ta := 1\n", "\ta := 1  \n", true, "[]", "[[7 9]]"},
		{"\ta := 1  \n", "\ta := 1\n", true, "[[7 9]]", "[]"},
		{"\ta := 1\n", "    a := 1\n", true, "[[0 1]]", "[[0 4]]"},
		{"x // é ü\n", "x //  é ü\n", true, "[[4 5]]", "[[4 6]]"},
		{"a b\n", "a  b\n", true, "[[1 2]]", "[[1 3]]"},
		// a real change: only trailing blanks, never the spaces between words
		{"a := 1\n", "a := 2 \n", false, "[]", "[[6 7]]"},
		{"a := 1\n", "a := 2\n", false, "[]", "[]"},
		// a line ending is never a blank, and a change of one is not blank-only
		{"a\n", "a\r\n", false, "[]", "[]"},
		{"", "\t\r\n", true, "[]", "[[0 1]]"},
		{"a\r\n", "a  \r\n", true, "[]", "[[1 3]]"},
		{"a", "a  ", true, "[]", "[[1 3]]"},
		// an indent changed beside a real change: the pair's blanks
		{"\ta := 1\n\tb := 2\n", "    a := 1\n\tb := 3\n", false, "[[0 1]]", "[[0 4]]"},
		{"\ta := 1\r\n\tb := 2\r\n", "    a := 1\r\n\tb := 3\r\n", false, "[[0 1]]", "[[0 4]]"},
	}
	for _, c := range cases {
		p := Part{Lines: true, Old: []byte(c.old), New: []byte(c.new)}
		if p.BlankOnly() != c.blankOnly {
			t.Errorf("%q→%q: BlankOnly %v", c.old, c.new, !c.blankOnly)
		}
		o, n := p.ShownBlanks()
		if fmt.Sprint(nz(o)) != c.wantOld || fmt.Sprint(nz(n)) != c.wantN {
			t.Errorf("%q→%q: shown %v %v, want %s %s", c.old, c.new, o, n, c.wantOld, c.wantN)
		}
		for _, side := range []struct {
			b  string
			rs [][2]int
		}{{c.old, o}, {c.new, n}} {
			for _, r := range side.rs {
				for _, ch := range side.b[r[0]:r[1]] {
					if ch != ' ' && ch != '\t' {
						t.Errorf("%q: range %v holds %q", side.b, r, ch)
					}
				}
			}
		}
	}
}

func nz(r [][2]int) [][2]int {
	if r == nil {
		return [][2]int{}
	}
	return r
}

// A line of the document that differs from its source only by escaped
// trailing blanks and its ending's mark (not a lone CR) is Trail, never
// Exact; any other escape is neither.
func TestTFWSLineTrail(t *testing.T) {
	for _, c := range []struct {
		line  string
		trail bool
	}{{"\t\n", true}, {"  \n", true}, {"x \n", true}, {"x\t\n", true}, {"x\n", false}, {"​ \n", false}, {"x \r\n", true}, {"x\r\n", true}, {"x ", true}, {"x\r", false}, {"x \r", false}} {
		ls := appendSide(nil, LineNew, 0, 0, []byte(c.line), 0)
		if len(ls) != 1 || ls[0].Trail != c.trail || ls[0].Trail && ls[0].Exact {
			t.Errorf("%q: %+v", c.line, ls)
		}
	}
}
