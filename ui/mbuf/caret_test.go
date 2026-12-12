package mbuf

import (
	"flag"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

var (
	caretSeeds = flag.Int("mb.caretseeds", 60, "seeds of TestCaretShown")
	caretSteps = flag.Int("mb.caretsteps", 80, "steps per seed of TestCaretShown")
)

// The caret invariant, at random (many seeds): the reader expands, shrinks,
// zooms and folds excerpts (the one with the caret and others, so that one
// grows over the caret's: "shown above"), moves and crosses with the arrows
// (Shift too), adds cursors above and below (cmd-alt-up/down, also at an
// excerpt's edge) and types tokens, some with line breaks (Enter in a
// folded excerpt). After every step:
//   - the item with the caret shows lines, and every caret and selection
//     end lies on a line it shows (view.Editor.keepShown,
//     view.List.keepFocusShown);
//   - no two cursors are on one place;
//   - a typed token is in the buffer once per cursor, every copy on a line
//     the excerpt typed in shows; or it is in no buffer and the strip was
//     told why (List.Say): typed text is never lost silently and never lands
//     on a hidden line.
func TestCaretShown(t *testing.T) {
	seeds, steps := *caretSeeds, *caretSteps
	if testing.Short() {
		seeds = min(seeds, 16)
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			caretShown(t, int64(seed), steps)
		})
	}
}

func caretShown(t *testing.T, seed int64, steps int) {
	rnd := rand.New(rand.NewSource(seed))
	s := newSides(t, seed, rnd)
	m, l, sf, fail, frame := s.m, s.l, s.sf, s.fail, s.frame
	var said []string
	l.Say = func(n string) { said = append(said, n) }
	m.Say = l.Say
	l.KeepCaret = true
	sf.Send(port.FocusEvent{Focused: true})
	frame()

	winOf := func(id view.ItemID) (win, bool) {
		for _, w := range expectWindows(m) {
			if w.id == id {
				return w, true
			}
		}
		return win{}, false
	}
	liveIDs := func() []view.ItemID {
		var out []view.ItemID
		for _, w := range expectWindows(m) {
			if w.live {
				out = append(out, w.id)
			}
		}
		return out
	}
	var made [4]int // tokens typed in, refused visibly; cursors added; focus moves out of a hidden item
	for step := range steps {
		said = said[:0]
		id, ed := l.Focused()
		switch op := rnd.Intn(16); {
		case op < 2: // the reader clicks a line of an excerpt
			var ok []win
			for _, w := range expectWindows(m) {
				if w.live && !w.hide {
					ok = append(ok, w)
				}
			}
			if len(ok) == 0 {
				continue
			}
			w := ok[rnd.Intn(len(ok))]
			text := w.doc.Buf.Snapshot().Text()
			line := w.first + rnd.Intn(w.last-w.first+1)
			at := text.LineStart(line) + rnd.Intn(text.LineEnd(line)-text.LineStart(line)+1)
			l.FocusItem(sf, w.id)
			l.EditorOf(w.id).SelectRange(sf, at, at)
			s.log = append(s.log, fmt.Sprintf("click excerpt %s line %d", w.key, line+1))
		case op < 6: // expand, shrink, zoom or fold: the caret's excerpt, or another
			ids := liveIDs()
			target := id
			if ed == nil || rnd.Intn(3) == 0 {
				target = ids[rnd.Intn(len(ids))]
			}
			l.HoldCaret()
			what := [...]string{"above", "below", "shrink", "zoom", "fold"}[rnd.Intn(5)]
			switch what {
			case "above", "below":
				m.ExpandItem(target, what == "above")
			case "shrink":
				m.ShrinkItem(target)
			case "zoom":
				m.ZoomItem(target)
			case "fold": // as the host does (ui, job B): a fold of the caret's item takes the caret to the head first
				if hd, _ := m.HeadOf(target); hd != 0 && id != 0 && func() bool { h, _ := m.HeadOf(id); return h == hd }() {
					l.Unfocus(sf)
				}
				m.FoldItem(target)
			}
			s.log = append(s.log, fmt.Sprintf("%s item %d (caret in %d)", what, target, id))
			if rnd.Intn(2) == 0 {
				frame() // else the next key comes before any frame
			}
		case op < 10: // arrows: move, cross, select
			k := [...]port.Key{port.KeyUp, port.KeyDown, port.KeyLeft, port.KeyRight}[rnd.Intn(4)]
			var mods port.Mods
			if rnd.Intn(4) == 0 {
				mods = port.ModShift
			}
			sf.Send(port.Stroke{Key: k, Mods: mods})
			s.log = append(s.log, fmt.Sprintf("key %v mods %v", k, mods))
		case op < 12: // a cursor above or below
			k := port.KeyDown
			if rnd.Intn(2) == 0 {
				k = port.KeyUp
			}
			// lines with a cursor: the list does not wrap, so a cursor added
			// is on a line that had none (never one clamped back onto the
			// edge line: each key would go in twice there)
			lines := func() (n, distinct int) {
				if ed == nil {
					return 0, 0
				}
				text := ed.Doc.Buf.Snapshot().Text()
				seen := map[int]bool{}
				for _, r := range ed.Selections().Ranges() {
					n++
					seen[text.OffsetToPoint(r.Head).Line] = true
				}
				return n, len(seen)
			}
			n, d := lines()
			sf.Send(port.Stroke{Key: k, Mods: port.ModCmd | port.ModAlt})
			if n2, d2 := lines(); n2 > n {
				made[2]++
				if d2 <= d {
					fail("cmd-alt-%v added a cursor on a line that had one (%d cursors on %d lines)", k, n2, d2)
				}
			}
			s.log = append(s.log, fmt.Sprintf("cmd-alt-%v", k))
		default: // type
			frame()
			id, ed = l.Focused()
			if ed == nil && !slices.ContainsFunc(expectWindows(m), func(w win) bool { return w.live && !w.hide }) {
				continue // every excerpt folded away (job B): no line to hold a caret
			}
			if ed == nil {
				fail("no item has the caret though the list has the keys")
			}
			k := len(ed.Selections().Ranges())
			tok := fmt.Sprintf("<%d>", step)
			typed := tok
			switch rnd.Intn(4) {
			case 0:
				typed = "\n" + tok
			case 1:
				typed = tok + "\n"
			}
			hidden, atHead := false, false
			if rnd.Intn(4) == 0 { // a fold or a grow right before the key, no frame between
				ids := liveIDs()
				l.HoldCaret()
				if rnd.Intn(2) == 0 {
					l.Unfocus(sf) // as the host does (ui, job B): the caret goes to the head, which holds no text
					m.FoldItem(id)
					atHead = true
					s.log = append(s.log, fmt.Sprintf("fold item %d (no frame)", id))
				} else {
					other := ids[rnd.Intn(len(ids))]
					m.ExpandItem(other, false)
					s.log = append(s.log, fmt.Sprintf("below item %d (no frame)", other))
				}
				hidden = true
			}
			sf.Type(typed)
			s.log = append(s.log, fmt.Sprintf("type %q (%d cursors, item %d)", typed, k, id))
			frame()
			n := strings.Count(s.allText(), tok)
			if n == 0 {
				if len(said) == 0 && !atHead {
					fail("typed %q is in no buffer and nothing said why", typed)
				}
				made[1]++
				break
			}
			made[0]++
			at, _ := l.Focused()
			if !hidden && n != k {
				fail("typed %q is in the buffers %d times, with %d cursors", typed, n, k)
			}
			if hidden && n > k {
				fail("typed %q is in the buffers %d times, with at most %d cursors", typed, n, k)
			}
			w, ok := winOf(at)
			if !ok || !w.live || w.hide {
				fail("the item typed in (%d) shows no lines", at)
			}
			text := w.doc.Buf.Snapshot().Text()
			if c := strings.Count(text.Slice(text.LineStart(w.first), text.LineEnd(w.last)).String(), tok); c != n {
				fail("typed %q: %d of its %d copies are on lines excerpt %s shows (lines %d-%d):\n%s\nsaid %q", typed, c, n, w.key, w.first+1, w.last+1, text.String(), said)
			}
		}
		frame()
		if was := id; was != 0 {
			if w, ok := winOf(was); ok && w.hide {
				made[3]++
			}
		}
		at, ed := l.Focused()
		if ed == nil {
			continue
		}
		w, ok := winOf(at)
		if !ok || !w.live || w.hide {
			fail("the caret is in item %d, which shows no lines (%+v)", at, w)
		}
		text := w.doc.Buf.Snapshot().Text()
		rs := ed.Selections().Ranges()
		for i, r := range rs {
			for _, off := range [2]int{r.Anchor, r.Head} {
				if ln := text.OffsetToPoint(off).Line; ln < w.first || ln > w.last {
					fail("a selection end (%d) is on line %d; excerpt %s shows lines %d-%d", off, ln+1, w.key, w.first+1, w.last+1)
				}
			}
			if i > 0 && rs[i-1].To() >= r.From() && (r.Empty() || rs[i-1].To() > r.From()) {
				fail("two cursors on one place: %+v", rs)
			}
		}
	}
	t.Logf("tokens typed in %d, refused visibly %d; cursors added %d; steps from a hidden item %d", made[0], made[1], made[2], made[3])
}
