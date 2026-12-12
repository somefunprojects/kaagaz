package history

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/internal/idoracle"
)

// TestUndoTouchTable undoes every single-replacement group after every
// single-replacement edit by another actor, on a small text of unique
// runes, and checks against the identity oracle: the undo is the group's
// inverse r merged after the other edit f, so it must conflict exactly
// when r and f conflict by the design's rule or f's text is glued to r's
// at a word seam, and otherwise place every rune where it belongs.
func TestUndoTouchTable(t *testing.T) {
	base := "a.b,c"
	n := len([]rune(base))
	checked, conflicted := 0, 0
	for _, gr := range idoracle.Ranges(n) {
		for _, gt := range []string{"", "Gé"} {
			g := idoracle.Edit{Start: gr[0], End: gr[1], Text: gt}
			if g.Start == g.End && g.Text == "" {
				continue
			}
			post := idoracle.Apply(base, g)
			// r: the group's inverse, on post.
			r := idoracle.Edit{Start: g.Start, End: g.Start + len([]rune(g.Text)), Text: string([]rune(base)[g.Start:g.End])}
			for _, fr := range idoracle.Ranges(len([]rune(post))) {
				for _, ft := range []string{"", "Y", "~"} {
					f := idoracle.Edit{Start: fr[0], End: fr[1], Text: ft}
					if f.Start == f.End && f.Text == "" {
						continue
					}
					where := fmt.Sprintf("base %q, group %+v, then %+v on %q", base, g, f, post)
					b, h, c := setup(base)
					edit(t, b, human, runeReplace(base, g))
					c.tick(time.Second)
					edit(t, b, agent, runeReplace(post, f))
					after := idoracle.Apply(post, f)
					same := r.Start == f.Start && r.End == f.End && r.Text == f.Text
					res, err := h.Undo(human)
					if same && errors.Is(err, ErrNothing) {
						err = nil // already undone by the other edit: the group retires, nothing is left
					}
					if err != nil {
						t.Fatalf("%s: %v", where, err)
					}
					got := text(b)
					switch {
					case same:
						if len(res.Conflicts) != 0 || got != after {
							t.Fatalf("%s: an edit identical to the undo: %+v %q", where, res.Conflicts, got)
						}
					case idoracle.Conflicts(f, r) || gluedNaive(post, r, f):
						conflicted++
						if len(res.Conflicts) == 0 || got != after {
							t.Fatalf("%s: want a conflict, got %+v and %q", where, res.Conflicts, got)
						}
					default:
						if len(res.Conflicts) != 0 {
							t.Fatalf("%s: unexpected conflict %+v", where, res.Conflicts)
						}
						if err := idoracle.Check(post, f, r, got); err != nil {
							t.Fatalf("%s: %v", where, err)
						}
					}
					checked++
				}
			}
		}
	}
	t.Logf("%d cases, %d conflicts", checked, conflicted)
}

func runeReplace(s string, e idoracle.Edit) change.Replace {
	return change.Replace{Start: idoracle.ByteOffset(s, e.Start), End: idoracle.ByteOffset(s, e.End), Text: e.Text}
}

// gluedNaive is the glue rule written over runes: f's text meets r's at a
// seam of two word characters.
func gluedNaive(post string, r, f idoracle.Edit) bool {
	p, ft, rt := []rune(post), []rune(f.Text), []rune(r.Text)
	if len(ft) == 0 {
		return false
	}
	w := func(a, b rune) bool { return isWord(a) && isWord(b) }
	if r.End > r.Start {
		switch {
		case f.Start == r.End:
			return w(p[r.End-1], ft[0])
		case f.End == r.Start:
			return w(ft[len(ft)-1], p[r.Start])
		}
		return false
	}
	switch {
	case len(rt) == 0:
		return false
	case f.Start == f.End && f.Start == r.Start:
		return w(ft[len(ft)-1], rt[0]) || w(rt[len(rt)-1], ft[0])
	case f.End == r.Start:
		return w(ft[len(ft)-1], rt[0])
	case f.Start == r.Start:
		return w(rt[len(rt)-1], ft[0])
	}
	return false
}
