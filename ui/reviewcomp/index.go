package reviewcomp

import (
	"slices"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// index fills what rows are looked up by, and what the snapshot counts of
// each segment. Once, when the store is built: indexInit, then indexAt for
// every item in order (a build's pass, R102), with the segment that holds
// it.
func (s *store) index() {
	s.indexInit()
	k := 0
	for i := range s.items {
		for k < len(s.segs) && s.segs[k].hi <= i {
			k++
		}
		s.indexAt(i, s.segs[k])
	}
}

func (s *store) indexInit() {
	s.byID = make(map[view.ItemID]int, len(s.items))
}

func (s *store) indexAt(i int, g *seg) {
	it := s.items[i]
	s.byID[it.ID] = i
	st := s.state[i]
	if st == nil {
		return
	}
	if st.fileOnly && it.Head != nil && it.Head.Kind == view.HeadFile {
		g.heads++ // a folded file's head stands for its items: a stop, folded (ItemHeads)
		g.folded++
		return
	}
	if it.ID == st.card {
		live := slices.ContainsFunc(st.lives, (*excerpt).mutable)
		if it.Head != nil && it.Head.Kind == view.HeadItem {
			g.heads++
			g.contents = append(g.contents, st.it.Content)
			if live {
				g.live = append(g.live, st.it.Content)
			}
			if !live || st.hasCopy {
				g.copies++
			}
			if it.Head.Folded {
				g.folded++
			}
		}
		if st.it.State == reviewdoc.Reviewed && live {
			g.reviewed = append(g.reviewed, st)
		}
	}
}
