package mbuf

import (
	"flag"
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/view"
)

var undoSeeds = flag.Int("mb.undoseeds", 40, "seeds of TestViewUndoRandom")

// R51/R52 at random: the person types in excerpts and in the first file's
// tab, and undoes and redoes from the multibuffer (any excerpt, ViewUndo;
// out of sight, two presses, or one press and an arrow key that cancels;
// a change no excerpt can show enters the file, then back) and from the
// tab, against a model: per file, a stack of person groups to
// undo and one to redo, each group with the sequence number of when it was
// last pushed; a new group clears redo in every file (view DECISIONS.md,
// "a new edit clears redo session-wide"). The multibuffer's undo takes the group with the highest
// number among its files' undo tops (redo: redo tops); the tab's takes its
// file's top. After every step:
//   - every typed token is in the text exactly while the model has it on
//     an undo stack: no group is undone twice, none is skipped, and the
//     order across files is the order they were made;
//   - each file's history holds as many person groups as the model;
//   - the tab and the multibuffer agree (one document, one stack), and each
//     excerpt shows exactly its lines (check), grown to show what an undo
//     took or put back where none showed it;
//   - the token an undo or redo from the multibuffer took out or put back
//     is on a line an excerpt (or the file entered) shows;
//   - a first press changes no text; a cancelled one changes nothing.
func TestViewUndoRandom(t *testing.T) {
	seeds, steps := *undoSeeds, *threeSteps
	if testing.Short() {
		seeds = min(seeds, 8)
	}
	var total [4]int
	res := make(chan [4]int, seeds)
	t.Run("seeds", func(t *testing.T) {
		for seed := range seeds {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				res <- viewUndoRandom(t, int64(seed), steps)
			})
		}
	})
	close(res)
	for r := range res {
		for i := range r {
			total[i] += r[i]
		}
	}
	t.Logf("multibuffer undos and redos made %d (across files %d; entered file %d), tab undos and redos %d", total[0], total[1], total[3], total[2])
	if !t.Failed() && seeds >= 8 && (total[0] == 0 || total[1] == 0 || total[2] == 0) {
		t.Errorf("the seeds never made an undo from the multibuffer (%d), across files (%d) or from the tab (%d)", total[0], total[1], total[2])
	}
}

var tokRE = regexp.MustCompile(`<\d+>`)

func tokens(text string) []string { return tokRE.FindAllString(text, -1) }

// group is the model's person group: the token it typed and its sequence.
type group struct {
	tok string
	seq int
}

type fileModel struct{ undo, redo []group }

func viewUndoRandom(t *testing.T, seed int64, steps int) (stats [4]int) {
	rnd := rand.New(rand.NewSource(seed + 104729))
	s := newSides(t, seed, rnd)
	s.l.ViewUndo = true
	// a change no excerpt can show enters its file whole, as the pane does
	// (ui mbEnter); each step goes back after (mb.back)
	var back *view.Place
	s.l.EnterFile = func(_ port.Host, id view.ItemID) bool {
		pl := s.l.Place()
		fid, ok := s.m.Enter(id)
		if ok {
			s.l.Carry(id, fid)
			back = &pl
		}
		return ok
	}
	s.m.Rebuild() // the editors take the List's undo (List.hook, at the next take)
	s.frame()
	model := map[*view.Document]*fileModel{}
	seq := 0
	docOf := func(f string) *view.Document { d, _ := s.disk.Acquire(f); return d }
	for _, f := range s.files {
		model[docOf(f)] = &fileModel{}
	}
	key := func(redo bool) port.Stroke {
		st := port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd}
		if redo {
			st.Mods |= port.ModShift
		}
		return st
	}
	// typeAt types tok at the start of a random line of doc that starts
	// with no token: never next to the text of another group (which would
	// join it, history's grouping), never a line break.
	pickLine := func(doc *view.Document, lines []int) (int, bool) {
		text := doc.Buf.Snapshot().Text()
		var ok []int
		for _, l := range lines {
			if !strings.HasPrefix(text.Slice(text.LineStart(l), text.LineEnd(l)).String(), "<") {
				ok = append(ok, l)
			}
		}
		if len(ok) == 0 {
			return 0, false
		}
		return ok[rnd.Intn(len(ok))], true
	}
	// undo pops the model's group of doc (or the newest across files, mb)
	// and returns it with its document; ok false: nothing to do.
	pop := func(redo bool, only *view.Document) (*view.Document, group, bool) {
		var best *view.Document
		inView := map[*view.Document]bool{} // the multibuffer's files
		for _, w := range expectWindows(s.m) {
			inView[w.doc] = inView[w.doc] || w.live
		}
		for d, fm := range model {
			if (only != nil && d != only) || (only == nil && !inView[d]) {
				continue
			}
			st := fm.undo
			if redo {
				st = fm.redo
			}
			if len(st) == 0 {
				continue
			}
			if best == nil {
				best = d
				continue
			}
			bst := model[best].undo
			if redo {
				bst = model[best].redo
			}
			if st[len(st)-1].seq > bst[len(bst)-1].seq {
				best = d
			}
		}
		if best == nil {
			return nil, group{}, false
		}
		fm := model[best]
		var g group
		seq++
		if redo {
			g, fm.redo = fm.redo[len(fm.redo)-1], fm.redo[:len(fm.redo)-1]
			fm.undo = append(fm.undo, group{g.tok, seq})
		} else {
			g, fm.undo = fm.undo[len(fm.undo)-1], fm.undo[:len(fm.undo)-1]
			fm.redo = append(fm.redo, group{g.tok, seq})
		}
		return best, g, true
	}
	// newEdit is a new person group of tok in d: it clears redo in every
	// file, not only d's (view DECISIONS.md, "a new edit clears redo
	// session-wide"; history.Session): every redo group's seq is lower.
	newEdit := func(d *view.Document, tok string) {
		for _, fm := range model {
			fm.redo = nil
		}
		model[d].undo = append(model[d].undo, group{tok, seq})
	}
	var lastDoc *view.Document
	for step := range steps {
		tok := fmt.Sprintf("<%d>", step)
		var ws []win
		for _, w := range expectWindows(s.m) {
			if w.live && !w.hide {
				ws = append(ws, w)
			}
		}
		redo := rnd.Intn(3) == 0
		name := map[bool]string{false: "undo", true: "redo"}[redo]
		switch op := rnd.Intn(10); {
		case op < 3 && len(ws) > 0: // type in an excerpt
			w := ws[rnd.Intn(len(ws))]
			var lines []int
			for l := w.first; l <= w.last; l++ {
				lines = append(lines, l)
			}
			line, ok := pickLine(w.doc, lines)
			if !ok {
				break
			}
			at := w.doc.Buf.Snapshot().Text().LineStart(line)
			s.l.FocusItem(s.sf, w.id)
			s.l.EditorOf(w.id).SelectRange(s.sf, at, at)
			s.sf.Type(tok)
			seq++
			newEdit(w.doc, tok)
			s.log = append(s.log, fmt.Sprintf("type %s in excerpt %s at line %d", tok, w.key, line+1))
		case op < 5: // type in the tab
			text := s.tabDoc.Buf.Snapshot().Text()
			var lines []int
			for l := 0; l < text.LineCount()-1; l++ {
				lines = append(lines, l)
			}
			line, ok := pickLine(s.tabDoc, lines)
			if !ok {
				break
			}
			at := text.LineStart(line)
			s.tab.SelectRange(s.tabSf, at, at)
			s.tabSf.Type(tok)
			seq++
			newEdit(s.tabDoc, tok)
			s.log = append(s.log, fmt.Sprintf("type %s in the tab at line %d", tok, line+1))
		case op < 8 && len(ws) > 0: // undo or redo in the multibuffer, asked in any excerpt (R110: always one press)
			w := ws[rnd.Intn(len(ws))]
			d, g, ok := pop(redo, nil)
			line := -1 // the line the token is on, before an undo takes it out
			if ok && !redo {
				text := d.Buf.Snapshot().Text()
				if i := strings.Index(text.String(), g.tok); i >= 0 {
					line = text.OffsetToPoint(i).Line
				}
			}
			s.l.FocusItem(s.sf, w.id)
			s.sf.Send(key(redo))
			s.frame()
			s.log = append(s.log, fmt.Sprintf("%s in the multibuffer (asked in excerpt %s): the model takes %q", name, w.key, g.tok))
			if s.l.UndoPending() {
				s.fail("R110: UndoPending must always be false")
			}
			if !ok {
				break
			}
			stats[0]++
			if lastDoc != nil && d != lastDoc {
				stats[1]++
			}
			lastDoc = d
			// it is shown now, where it was taken out or put back
			shown := false
			for _, w2 := range expectWindows(s.m) {
				if w2.live && !w2.hide && w2.doc == d && ((redo && shows(w2, g.tok)) || (!redo && line >= w2.first && line <= w2.last)) {
					shown = true
				}
			}
			if s.m.Entered() != "" {
				shown = true // the file whole
				stats[3]++
			}
			if !shown {
				s.fail("%s of %q (line %d) from the multibuffer: no excerpt shows where it happened; windows %+v\n%s", name, g.tok, line+1, expectWindows(s.m), s.sf.Dump())
			}
		case op < 9: // undo or redo in the tab: that file's only
			s.tabSf.Send(key(redo))
			s.frame()
			_, g, ok := pop(redo, s.tabDoc)
			s.log = append(s.log, fmt.Sprintf("%s in the tab: the model takes %q", name, g.tok))
			if ok {
				stats[2]++
			}
		default:
			s.frame()
		}
		if back != nil { // mb.back
			s.m.Back()
			s.l.Restore(*back)
			back = nil
			s.frame()
		}
		s.settle()
		check(t, s.m, s.l, s.fail, &[4]int{})
		// the text holds a token exactly while it is on an undo stack
		all := s.allText()
		for d, fm := range model {
			text := d.Buf.Snapshot().Text().String()
			for _, g := range fm.undo {
				if strings.Count(text, g.tok) != 1 {
					s.fail("%q is to be in the text once (on the undo stack), is in it %d times:\n%s", g.tok, strings.Count(all, g.tok), all)
				}
			}
			for _, g := range fm.redo {
				if strings.Contains(all, g.tok) {
					s.fail("%q is to be out of the text (on the redo stack):\n%s", g.tok, all)
				}
			}
			u, r := d.Hist.Groups(view.Human)
			if len(u) != len(fm.undo) || len(r) != len(fm.redo) {
				s.fail("%s: the history has %d groups to undo and %d to redo, the model %d and %d", d.Path, len(u), len(r), len(fm.undo), len(fm.redo))
			}
		}
		if s.tab.Doc != s.tabDoc || s.tabDoc != docOf(s.files[0]) {
			s.fail("the tab is not on the file's one document")
		}
	}
	return stats
}

// shownIn reports whether lines w.first..w.last of text hold tok.
func shownIn(text string, w win, tok string) bool {
	ls := strings.SplitAfter(text, "\n")
	if !w.live || w.hide || w.last >= len(ls) {
		return false
	}
	return strings.Contains(strings.Join(ls[w.first:w.last+1], ""), tok)
}

func sameGroups(a, b []history.GroupInfo) bool { return slices.Equal(ids(a), ids(b)) }

func ids(gs []history.GroupInfo) []history.GroupID {
	out := make([]history.GroupID, len(gs))
	for i, g := range gs {
		out[i] = g.ID
	}
	return out
}
