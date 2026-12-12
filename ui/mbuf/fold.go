package mbuf

import (
	"slices"
	"strconv"

	"github.com/somefunprojects/kaagaz/view"
)

// Folds of a multibuffer (MB's doc, "Fold"): a head row folds what it
// heads. One map is the state, m.folded (head key: folded); the rest is
// worked out by each build (fold).

// fold marks, in items (a build's, before its edge rows: withEdges folds
// an excerpt's rows with it), what the folded heads hide, and gives every
// head that heads text its fold control first (view.CellFold, a chevron); a
// folded one ends with what Notes says it hides and "⋯ N lines · unfold"
// (N the text lines hidden, R70b: the same at any width; a group's heading
// counts the files). A hidden item's Card is the head that hides it
// (List.HoldFold).
//
// What is hidden is worked out first, for every head, and counted after:
// a folded item's lines are clipped only by items the reader sees or the
// same fold hides (sees), so no count is made before every fold is known.
func (m *MB) fold(items []view.Item) []view.Item {
	type head struct {
		key  string
		rank int
	}
	heads, keys := map[view.ItemID]head{}, map[view.ItemID]string{}
	for _, e := range m.es {
		id := view.ItemID(m.ids.ID(e.Key))
		if e.Head != nil {
			heads[id] = head{e.Key, e.Rank}
		}
		keys[id] = e.Key
	}
	for _, lv := range m.lives {
		lv.hider, lv.foldN = "", -1
	}
	type span struct {
		i, end, files int
		h             head
		folded        bool
	}
	var spans []span
	m.hidden, m.heads = map[string]string{}, nil
	for i := 0; i < len(items); i++ {
		h, ok := heads[items[i].ID]
		if !ok || items[i].Kind != view.Header {
			continue
		}
		end := i + 1 // what it heads: items[i+1:end]
		files, text := 0, false
		for ; end < len(items); end++ {
			o, isHead := heads[items[end].ID]
			if isHead && items[end].Kind == view.Header {
				if o.rank >= h.rank {
					break
				}
				files++
			}
			text = text || items[end].Kind == view.TextWindow
		}
		if !text {
			continue // heads no text (nothing, a file loading or gone): nothing to fold
		}
		// a head a folded group hides is not worked out as folded: the
		// group's pass hid its rows, and stays their hider (reveal)
		folded := m.folded[h.key] && !items[i].Folded
		m.heads = append(m.heads, Head{ID: items[i].ID, Key: h.key, Rank: h.rank, Folded: m.folded[h.key], Hidden: items[i].Folded})
		spans = append(spans, span{i, end, files, h, folded})
		if folded {
			for k := i + 1; k < end; k++ {
				items[k].Folded, items[k].Card = true, items[i].ID
				if key := keys[items[k].ID]; key != "" {
					m.hidden[key] = h.key
					if lv := m.lives[key]; lv != nil {
						lv.hider = h.key
					}
				}
			}
		}
	}
	for _, lv := range m.lives {
		if lv.run != nil {
			lv.run.snap = nil // worked out with the folds before
		}
		if lv.hider != "" {
			lv.foldN = lv.shownLines(lv.Doc.Buf.Snapshot())
		}
	}
	for _, f := range spans {
		i, h, folded := f.i, f.h, f.folded
		c := *items[i].Head
		chev := view.HeadCell{Role: view.CellFold, Text: "fold", Action: ActFold + h.key}
		if folded {
			chev.Text = "unfold"
		}
		// before the spring (drawn in the row's margin, view.CellFold); a
		// folded head keeps no excerpt cells: they act on hidden lines
		sp := slices.IndexFunc(c.Cells, func(x view.HeadCell) bool { return x.Role == view.CellSpring })
		if sp < 0 {
			sp = len(c.Cells)
		}
		rest := c.Cells[sp:]
		if folded {
			rest = nil
		}
		c.Cells = append(append(slices.Clone(c.Cells[:sp]), chev), rest...)
		if folded {
			if !hasSpring(c.Cells) {
				c.Cells = append(c.Cells, view.HeadCell{Role: view.CellSpring})
			}
			if n := m.notes[items[i].ID]; n != "" {
				c.Cells = append(c.Cells, view.HeadCell{Role: view.CellSuspicion, Text: n})
			}
			what := "⋯ " + count(hiddenLines(items[i+1:f.end]), "line") + " · unfold"
			if h.rank > 0 {
				what = "⋯ " + count(f.files, "file") + " · unfold"
			}
			c.Cells = append(c.Cells, view.HeadCell{Role: view.CellDim, Text: what})
			c.Folded = true
		}
		items[i].Head = &c
	}
	return items
}

// hiddenLines is the text lines items show (their windows, the clip
// applied): what a folded head hides. Only folded heads count them, inside
// remember (each window walks the items above it).
func hiddenLines(items []view.Item) int {
	n := 0
	for _, it := range items {
		if t := it.Text; t != nil && t.Window != nil && t.Doc != nil {
			if w, ok := t.Window(t.Doc.Buf.Snapshot()); ok && !w.Hide {
				n += w.Last - w.First + 1
			}
		}
	}
	return n
}

func hasSpring(cs []view.HeadCell) bool {
	for _, c := range cs {
		if c.Role == view.CellSpring {
			return true
		}
	}
	return false
}

// count is n and noun, plural unless n is 1.
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// FoldHead folds what head row id heads, or unfolds it. It reports whether
// id is a head of the entries.
func (m *MB) FoldHead(id view.ItemID) bool {
	for _, e := range m.es {
		if e.Head != nil && view.ItemID(m.ids.ID(e.Key)) == id {
			m.SetFolds(!m.folded[e.Key], id)
			return true
		}
	}
	return false
}

// HeadOf is the head row that item id is under: the nearest head of the
// entries above it (id itself if it is one). ok is false for none.
func (m *MB) HeadOf(id view.ItemID) (view.ItemID, bool) {
	var hd view.ItemID
	for _, e := range m.es {
		eid := view.ItemID(m.ids.ID(e.Key))
		if e.Head != nil {
			hd = eid
		}
		if eid == id {
			return hd, hd != 0
		}
	}
	return 0, false
}

// FoldItem folds the head that item id is under (HeadOf), or unfolds it:
// the item key with the caret in an excerpt. It reports whether there is
// such a head.
func (m *MB) FoldItem(id view.ItemID) bool {
	hd, ok := m.HeadOf(id)
	return ok && m.FoldHead(hd)
}

// Folded reports whether the entry of key is folded: a head that is, or an
// entry a folded head hides.
func (m *MB) Folded(key string) bool { return m.folded[key] || m.hidden[key] != "" }

// Head is a head row of the last build that heads something.
type Head struct {
	ID     view.ItemID
	Key    string
	Rank   int
	Folded bool // folded by the reader
	Hidden bool // a folded head above hides it
}

// Heads is the heads of the last build that head something, in order (ui's
// fold-all key).
func (m *MB) Heads() []Head { return m.heads }

// SetFolds folds (or unfolds) each of the heads ids, and builds once.
func (m *MB) SetFolds(fold bool, ids ...view.ItemID) {
	for _, e := range m.es {
		if e.Head == nil || !slices.Contains(ids, view.ItemID(m.ids.ID(e.Key))) {
			continue
		}
		if fold {
			m.folded[e.Key] = true
		} else {
			delete(m.folded, e.Key)
		}
	}
	m.Rebuild()
}

// Hider is the head whose fold hides item id (a code item, or a head under
// a folded group's heading), or 0: the head the caret goes to when its
// item folds away.
func (m *MB) Hider(id view.ItemID) view.ItemID {
	for _, e := range m.es {
		if view.ItemID(m.ids.ID(e.Key)) == id {
			if h := m.hidden[e.Key]; h != "" {
				return view.ItemID(m.ids.ID(h))
			}
		}
	}
	return 0
}

// HiddenBy is, per folded head that hides code items, those items (what
// SetNotes is about: the host knows what they hold).
func (m *MB) HiddenBy() map[view.ItemID][]view.ItemID {
	out := map[view.ItemID][]view.ItemID{}
	for _, e := range m.es {
		if h := m.hidden[e.Key]; h != "" && e.Code != nil {
			hd := view.ItemID(m.ids.ID(h))
			out[hd] = append(out[hd], view.ItemID(m.ids.ID(e.Key)))
		}
	}
	return out
}

// SetNotes sets, per folded head, the words its head says of what the fold
// hides (unsaved edits, drafts: the host's to know), and builds if they
// changed.
func (m *MB) SetNotes(notes map[view.ItemID]string) {
	if len(notes) == len(m.notes) {
		same := true
		for k, v := range notes {
			same = same && m.notes[k] == v
		}
		if same {
			return
		}
	}
	m.notes = notes
	m.Rebuild()
}
