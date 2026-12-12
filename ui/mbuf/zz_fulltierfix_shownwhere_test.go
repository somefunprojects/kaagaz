package mbuf

import (
	"testing"
)

// Reviewer of t3/fulltier-test-fixes (67abf3f85): the three words a hidden
// item's note can say ("shown above", "shown below", "shown above and below",
// ui/mbuf/DECISIONS.md 53, shownAt in mb.go) are chosen by which of its lines
// the items before it show. TestThreeSides' oracle (expectWindows) now works
// the words out, but at -short (8 seeds of 40 steps) it never builds the two
// cases whose words are not "shown below": a product that says "shown above
// and below" for a hidden item whose lines are all shown above, or never says
// "shown above and below", or says "shown above" when some lines are shown
// below, stays green there. These three fixed fixtures name each word.
func TestZZFulltierFixShownWhereWords(t *testing.T) {
	cases := []struct {
		name string
		es   []Entry
		key  string // the hidden item
		want string
	}{
		// "in" is enclosed by the later "out" and no earlier item shows a line of it
		{"below", []Entry{nbCode("in", 5, 6, 0, 0), nbCode("out", 2, 10, 0, 0)}, "in", "shown below"},
		// "in" (5-6) is enclosed by the later "out" (4-10); the earlier "k" (3-8) is not, and shows both lines
		{"above", []Entry{nbCode("k", 3, 8, 0, 0), nbCode("in", 5, 6, 0, 0), nbCode("out", 4, 10, 0, 0)}, "in", "shown above"},
		// "in" (5-8) is enclosed by "out" (4-10); "k" (3-6) shows its first two lines only
		{"above and below", []Entry{nbCode("k", 3, 6, 0, 0), nbCode("in", 5, 8, 0, 0), nbCode("out", 4, 10, 0, 0)}, "in", "shown above and below"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newDisk(map[string]string{"a": lines20()})
			m := New(d)
			defer m.Close()
			m.Set(c.es)
			var keys []string
			for _, e := range c.es {
				keys = append(keys, e.Key)
			}
			doc := d.docs["a"]
			nbOnce(t, m, doc, keys, c.name)
			for _, r := range rev1Rows(t, m, doc, keys) {
				if r.key != c.key {
					continue
				}
				if r.end >= r.first {
					t.Fatalf("%s: %s is not hidden (shows lines %d-%d)", c.name, r.key, r.first, r.end)
				}
				if r.note != c.want {
					t.Errorf("%s: %s says %q, want %q", c.name, r.key, r.note, c.want)
				}
				return
			}
			t.Fatalf("%s: no row for %s", c.name, c.key)
		})
	}
}
