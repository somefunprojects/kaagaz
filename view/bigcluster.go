package view

import (
	"slices"

	"github.com/rivo/uniseg"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Clusters of thousands of bytes (R17: one huge cluster is one piece
// however long).
//
// Finding where a cluster of a base and 20,000 marks begins and ends costs
// its length: no place inside it is a boundary, so the segmenter has to run
// from its start. A caret next to it asks that several times a keystroke
// (snapping the selection, its x, the motion) and in every frame. So the
// ends of such a cluster, once found (lineText.windowAt), are positions
// (positions.big), moved through every edit by bigFollow and asked first
// (lineText.known). They stay exactly true or are dropped:
//
//   - an edit inside the cluster, or over either end, drops it;
//   - an edit elsewhere moves it. Whether its ends are still boundaries
//     depends, under UAX #29, on its first and last characters and the
//     ones now beside them, and on text further back only when its first
//     character is a regional indicator, an emoji after a joiner, a
//     conjunct consonant after a linker or an extender (GB9c, GB11, GB12,
//     GB13);
//   - so an edit at an end, or before the cluster, marks that end to be
//     looked at again; knownCluster checks it against the text of now and
//     keeps the cluster only if the end is a boundary whatever stands
//     further away (endHolds), and drops it otherwise.
//
// Cost: a look at two characters per remembered cluster per question; at
// most maxKnown are kept.

// knownCluster is one remembered cluster: the bytes [a, b) of the text.
type knownCluster struct {
	a, b           int
	checkA, checkB bool // an edit was at, or before, that end since it was last checked
}

const maxKnown = 8

// knownCluster returns the remembered cluster with a <= off <= b, if it is
// still one.
func (e *Editor) knownCluster(off int) (a, b int, ok bool) {
	for i := 0; i < len(e.big); i++ {
		k := &e.big[i]
		if off < k.a || off > k.b {
			continue
		}
		if k.checkA && !e.endHolds(k.a, true) || k.checkB && !e.endHolds(k.b, false) {
			e.big = slices.Delete(e.big, i, i+1)
			i--
			continue
		}
		k.checkA, k.checkB = false, false
		return k.a, k.b, true
	}
	return 0, 0, false
}

// learnCluster remembers the cluster [a, b) of the current text.
func (e *Editor) learnCluster(a, b int) {
	for _, k := range e.big {
		if k.a == a && k.b == b {
			return
		}
	}
	if len(e.big) >= maxKnown {
		e.big = slices.Delete(e.big, 0, 1)
	}
	e.big = append(e.big, knownCluster{a: a, b: b})
}

// endHolds reports that off, the start (start) or the end of a remembered
// cluster, is a cluster boundary of the current text whatever stands
// further away. A line's start or end always is; so is a certain boundary
// (certainBoundary). Otherwise, at the end: the character after it is
// ASCII (never an extender, a spacing mark, a regional indicator, an emoji,
// a conjunct consonant or Hangul) and the cluster's last character is not
// a prepended mark (GB9b). At the start: the character before it is ASCII
// (never a prepended mark, a joiner or a linker) and the cluster's first
// character neither attaches backwards (glue0) nor is a regional indicator.
func (e *Editor) endHolds(off int, start bool) bool {
	p, ps := e.text.Cursor(off).PrevRune()
	c, cs := e.text.Cursor(off).NextRune()
	if ps == 0 || cs == 0 || p == '\n' || c == '\n' || certainBoundary(p, c) {
		return true
	}
	if start {
		return p < 0x80 && !glue0(c) && !isRI(c)
	}
	return c < 0x80 && !attachesForward(p)
}

// attachesForward: r joins whatever follows it (a prepended mark, GB9b).
func attachesForward(r rune) bool {
	return uniseg.GraphemeClusterCount(string(r)+"a") == 1
}

// bigFollow carries the remembered clusters through one log entry.
func (e *Editor) bigFollow(cs change.Set) {
	if len(e.big) == 0 {
		return
	}
	eds := cs.Edits()
	out := e.big[:0]
	for _, k := range e.big {
		keep := true
		for _, ed := range eds {
			switch {
			case ed.Start < k.b && ed.End > k.a, ed.Start == k.a && ed.End > k.a:
				keep = false // inside it, or over an end
			case ed.Start <= k.a:
				k.checkA = true // before it, or at its start
			case ed.Start == k.b:
				k.checkB = true // at its end
			}
		}
		if !keep {
			continue
		}
		k.a, _ = cs.MapPos(k.a, rope.Right, change.Simple)
		k.b, _ = cs.MapPos(k.b, rope.Left, change.Simple)
		out = append(out, k)
	}
	clear(e.big[len(out):])
	e.big = out
}
