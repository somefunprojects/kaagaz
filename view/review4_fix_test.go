package view

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// The remembered clusters (bigcluster.go) answer every caret-stop question
// exactly as segmenting the text afresh does, through edits at, before,
// after and inside them of every kind of character that can join: marks,
// joiners, prepended marks, regional indicators, Hangul, line breaks.
func TestKnownClustersAnswerAsTheSegmenter(t *testing.T) {
	checked := 0
	defer func() {
		if checked < 1000 {
			t.Errorf("only %d questions asked next to a remembered cluster", checked)
		}
	}()
	adds := []string{"k", " ", "́", "‍", "؀", "🇯", "🇵", "ᄀ", "ᅡ", "\n", "😀", "ab", "क्"}
	for seed := int64(1); seed <= 40; seed++ {
		r := rand.New(rand.NewSource(seed))
		x := newHarness(t, "head\nx "+"a"+strings.Repeat("́", 1500+r.Intn(2000))+" y\ntail\n")
		e := x.ed
		for step := 0; step < 30; step++ {
			e.sync()
			if len(e.big) == 0 { // ask once so that the cluster is learnt
				ls := e.text.LineStart(1)
				e.lt().snap(1, min(e.text.LineEnd(1)-ls, 3000), false)
			}
			// edit near a remembered end, or anywhere
			at := r.Intn(e.text.Len() + 1)
			if len(e.big) > 0 && r.Intn(3) > 0 {
				k := e.big[r.Intn(len(e.big))]
				at = []int{k.a, k.b, k.a - 1, k.b + 1, k.a + 2 + r.Intn(max(1, k.b-k.a-2))}[r.Intn(5)]
			}
			at = e.text.ClipOffset(max(0, min(at, e.text.Len())), 0)
			to := at
			if r.Intn(4) == 0 {
				to = e.text.ClipOffset(min(e.text.Len(), at+r.Intn(4)), 0)
			}
			if _, err := e.AgentReplace(at, to, adds[r.Intn(len(adds))]); err != nil {
				t.Fatal(err)
			}
			e.sync()
			fresh := lineText{r: e.text}
			for line := 0; line < e.text.LineCount(); line++ {
				ls, n := fresh.bounds(line)
				if n <= longLineBytes {
					continue
				}
				var cols []int
				for _, k := range e.big {
					for _, c := range []int{k.a, k.b, k.a + 1, k.b - 1, k.b + 1, (k.a + k.b) / 2} {
						if c-ls >= 0 && c-ls <= n {
							cols = append(cols, c-ls)
						}
					}
				}
				for _, c := range cols {
					c = e.text.ClipOffset(ls+c, 0) - ls
					checked++
					mem := e.lt()
					if g, w := mem.snap(line, c, false), fresh.snap(line, c, false); g != w {
						t.Fatalf("seed %d step %d: snap(%d) = %d, the segmenter says %d", seed, step, c, g, w)
					}
					if g, w := mem.snap(line, c, true), fresh.snap(line, c, true); g != w {
						t.Fatalf("seed %d step %d: snap fwd(%d) = %d, the segmenter says %d", seed, step, c, g, w)
					}
					if g, w := mem.nextStop(line, c), fresh.nextStop(line, c); g != w {
						t.Fatalf("seed %d step %d: nextStop(%d) = %d, the segmenter says %d", seed, step, c, g, w)
					}
					if g, w := mem.prevStop(line, c), fresh.prevStop(line, c); g != w {
						t.Fatalf("seed %d step %d: prevStop(%d) = %d, the segmenter says %d", seed, step, c, g, w)
					}
					ga, gb := mem.clusterAt(ls, n, c)
					wa, wb := fresh.clusterAt(ls, n, c)
					if ga != wa || gb != wb {
						t.Fatalf("seed %d step %d: clusterAt(%d) = %d,%d, the segmenter says %d,%d", seed, step, c, ga, gb, wa, wb)
					}
				}
			}
		}
	}
}

// A long line's right-to-left script is the line's, through edits: when
// the last Hebrew letter goes, its tabs go to tab stops again, as in the
// same text as a short line; when one comes back, they are blanks.
func TestLongLineRTLIsOfTheLine(t *testing.T) {
	long := "שלום " + strings.Repeat("word ", 2000) + "abc\tdef " + strings.Repeat("word ", 200)
	x := newHarness(t, "head\n"+long+"\ntail\n")
	tab := 5 + strings.Index(long, "\t")
	width := func() float64 {
		x.setSel(0, selection.Caret(tab))
		x.frame()
		_, _, x0 := x.ed.caretPos(tab)
		_, _, x1 := x.ed.caretPos(tab + 1)
		return x1 - x0
	}
	if w := width(); w != testCW {
		t.Fatalf("with Hebrew: the tab is %.1f px, want one blank (%d)", w, testCW)
	}
	heb := len("שלום")
	x.setSel(0, selection.Range{Anchor: 5, Head: 5 + heb})
	x.typ("abcd")
	tab -= heb - 4
	if w := width(); w == testCW {
		t.Errorf("without Hebrew: the tab is still one blank (%.1f px)", w)
	}
	x.setSel(0, selection.Caret(5))
	x.typ("א")
	tab += len("א")
	if w := width(); w != testCW {
		t.Errorf("with Hebrew again: the tab is %.1f px, want one blank (%d)", w, testCW)
	}
}
