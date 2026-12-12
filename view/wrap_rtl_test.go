package view

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/somefunprojects/kaagaz/port"
)

// ctxShaper shapes like zzr3Shaper, but the first and the last cluster of
// whatever text it is given are wider by half a cell: as in a script whose
// letters take another form at the ends of what is shaped together, the
// same letters are wider on a row laid out alone than inside the line.
type ctxShaper struct{ zzr3Shaper }

func (f ctxShaper) ShapeLine(s string, r []port.FontRun) *port.ShapedLine {
	l := f.zzr3Shaper.ShapeLine(s, r)
	n := len(l.Clusters)
	if n == 0 {
		return l
	}
	grow := func(i int) {
		l.Clusters[i].Adv += f.W / 2
		for j := i + 1; j < n; j++ {
			l.Clusters[j].X += f.W / 2
		}
		l.Width += f.W / 2
	}
	grow(0)
	grow(n - 1)
	return l
}

// A row of a line with right-to-left script is laid out as its own text
// (W9). Whatever that layout measures, the row as drawn is no wider than
// the wrap width, blanks at its end and a row of one cluster apart; and a
// tab is as wide on the row as in the line.
func TestRTLRowsFitAsTheyAreDrawn(t *testing.T) {
	for _, sh := range []port.Shaper{zzr3Shaper{W: testCW}, ctxShaper{zzr3Shaper{W: testCW}}} {
		for seed := 1; seed <= 150; seed++ {
			r := rand.New(rand.NewSource(int64(seed)))
			words := []string{"שלום", "עולם", "مرحبا", "a", "word", "\t", "אב\tג", "日本", "longerword", "x\ty", "אבגדהוזחטיכלמנסעפצקרשת"}
			var sb strings.Builder
			for range 4 + r.Intn(30) {
				sb.WriteString(words[r.Intn(len(words))])
				if r.Intn(4) > 0 {
					sb.WriteString(" ")
				}
			}
			text := sb.String() + "ש"
			z := zzr3NewWrap(t, text, float32(90+r.Intn(300)), 4000, sh)
			e := z.x.ed
			e.Wrap, e.WrapIndent = true, []int{-1, 0, 3}[r.Intn(3)]
			z.frame()
			l := e.ln(0)
			at := 0
			for i := 0; i < l.rows(); i++ {
				rr := l.row(i)
				if rr.c0() != at || rr.c1() <= rr.c0() {
					t.Fatalf("seed %d: row %d is [%d, %d), the row before ended at %d", seed, i, rr.c0(), rr.c1(), at)
				}
				at = rr.c1()
				rowText := text[rr.c0():rr.c1()]
				body := strings.TrimRight(rowText, " \t")
				var used float32
				for _, c := range rr.ll.Clusters {
					if int(c.Byte) < len(body) {
						used += c.Adv
					}
				}
				if uniseg.GraphemeClusterCount(body) >= 2 && float32(rr.px)+used > e.wrapW+0.01 {
					t.Fatalf("seed %d (%T, width %v): row %d %q is drawn %v wide from x %v", seed, sh, e.wrapW, i, body, used, rr.px)
				}
				for _, c := range rr.ll.Clusters {
					if rowText[c.Byte] == '\t' && c.Adv > 2*testCW {
						t.Fatalf("seed %d: a tab on row %d is %v wide; in a line with right-to-left script it is one blank", seed, i, c.Adv)
					}
				}
			}
			if at != len(text) {
				t.Fatalf("seed %d: the rows end at %d of %d", seed, at, len(text))
			}
		}
	}
}
