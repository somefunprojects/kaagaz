package mbuf

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Reviewer rev1 of nb-excerpts: the clip of a run, by brute force.

// rev1Shown is, per item of m's snapshot on doc in list order, the lines it
// paints and what its "shown …" note says ("" for none).
type rev1Row struct {
	key        string
	first, end int // lines painted, [first, end]; end < first for none
	note       string
}

func rev1Rows(t *testing.T, m *MB, doc *view.Document, keys []string) []rev1Row {
	t.Helper()
	byID := map[view.ItemID]string{}
	for _, k := range keys {
		id, _ := m.ID(k)
		byID[view.ItemID(id)] = k
	}
	var out []rev1Row
	s := m.Snapshot()
	for i := range s.Len() {
		it := s.Item(i)
		k, ok := byID[it.ID]
		if !ok || it.Text == nil || it.Text.Doc != doc || it.Folded {
			continue
		}
		w, ok := it.Text.Window(doc.Buf.Snapshot())
		if !ok {
			t.Fatalf("%s: no window", k)
		}
		r := rev1Row{key: k, first: w.First, end: w.Last}
		if w.Hide {
			r.end = r.first - 1
			for _, b := range w.Blocks {
				if b.Key == keyShownAbove {
					r.note = b.Lines[0]
				}
			}
		}
		out = append(out, r)
	}
	return out
}

// Random overlapping excerpts of one file, in random order, up to eight:
// every line any of them has is shown exactly once, and an excerpt that
// says "shown above" ("shown below") has every line of its own shown by
// items above (below) it: the note is true.
func TestZZRev1ExcClipRandomNotesTrue(t *testing.T) {
	for seed := range 400 {
		rnd := rand.New(rand.NewSource(int64(seed)))
		d := newDisk(map[string]string{"a": lines20()})
		m := New(d)
		var es []Entry
		var keys []string
		n := 2 + rnd.Intn(7)
		for i := range n {
			f := 1 + rnd.Intn(19)
			l := min(20, f+rnd.Intn(8))
			k := fmt.Sprintf("x%d", i)
			es = append(es, nbCode(k, f, l, 0, 0))
			keys = append(keys, k)
		}
		m.Set(es)
		doc := d.docs["a"]
		what := fmt.Sprintf("seed %d %v", seed, func() (s []string) {
			for _, e := range es {
				s = append(s, fmt.Sprintf("%s:%d-%d", e.Key, e.Code.Ranges[0].First, e.Code.Ranges[0].Last))
			}
			return
		}())
		nbOnce(t, m, doc, keys, what)
		rows := rev1Rows(t, m, doc, keys)
		for i, r := range rows {
			if r.note == "" {
				continue
			}
			lv := m.lives[r.key]
			f, l, _ := lv.lines(doc.Buf.Snapshot())
			for ln := f; ln <= l; ln++ {
				by := -1
				for j, o := range rows {
					if ln >= o.first && ln <= o.end {
						by = j
					}
				}
				if r.note == "shown above" && by > i || r.note == "shown below" && by < i {
					t.Fatalf("%s: %s says %q but its line %d is shown by %s, which is not %s it", what, r.key, r.note, ln+1, rows[by].key, map[bool]string{true: "above", false: "below"}[r.note == "shown above"])
				}
			}
		}
		m.Close()
	}
}
