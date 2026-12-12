package mbuf

import (
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Builder's attacks on the clip, folds and failed reads (nb-excerpts).

// lines20 is a file of 20 lines, l1..l20.
func lines20() string {
	var b strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	return b.String()
}

// nbVisible counts, per line of doc, how many unfolded items of m show it.
func nbVisible(t *testing.T, m *MB, doc *view.Document) map[int]int {
	t.Helper()
	out := map[int]int{}
	s := m.Snapshot()
	for i := range s.Len() {
		it := s.Item(i)
		if it.Folded || it.Text == nil || it.Text.Doc != doc || it.Text.Window == nil {
			continue
		}
		w, ok := it.Text.Window(doc.Buf.Snapshot())
		if !ok || w.Hide {
			continue
		}
		if w.First > w.Last {
			t.Fatalf("item %d: window %+v is inside out", it.ID, w)
		}
		for ln := w.First; ln <= w.Last; ln++ {
			out[ln]++
		}
	}
	return out
}

// nbOwn is the union of the lines the live excerpts of keys show before any clip.
func nbOwn(m *MB, keys []string) map[int]bool {
	out := map[int]bool{}
	for _, k := range keys {
		if lv := m.lives[k]; lv != nil {
			if f, l, ok := lv.lines(lv.Doc.Buf.Snapshot()); ok {
				for ln := f; ln <= l; ln++ {
					out[ln] = true
				}
			}
		}
	}
	return out
}

// nbOnce fails unless every line of the unfolded excerpts keys is shown
// exactly once.
func nbOnce(t *testing.T, m *MB, doc *view.Document, keys []string, what string) {
	t.Helper()
	vis := nbVisible(t, m, doc)
	own := nbOwn(m, keys)
	for ln := range own {
		if vis[ln] != 1 {
			t.Fatalf("%s: line %d is shown %d times (shown %v)", what, ln+1, vis[ln], vis)
		}
	}
	for ln, n := range vis {
		if !own[ln] {
			t.Fatalf("%s: line %d shown (%d) but no unfolded excerpt has it", what, ln+1, n)
		}
	}
}

func nbCode(key string, first, last, before, after int) Entry {
	return Entry{Key: key, Code: &Code{Path: "a", Ranges: []Lines{{first, last}}, Before: before, After: after}}
}

// Three overlapping excerpts in every order, and one inside another in
// both orders: every line any of them has is shown exactly once.
func TestNBAttackOverlapsEveryOrder(t *testing.T) {
	sets := [][]Entry{
		{nbCode("a", 2, 6, 0, 0), nbCode("b", 4, 8, 0, 0), nbCode("c", 6, 10, 0, 0)},
		{nbCode("c", 6, 10, 0, 0), nbCode("b", 4, 8, 0, 0), nbCode("a", 2, 6, 0, 0)},
		{nbCode("b", 4, 8, 0, 0), nbCode("a", 2, 6, 0, 0), nbCode("c", 6, 10, 0, 0)},
		{nbCode("in", 5, 6, 0, 0), nbCode("out", 2, 10, 0, 0)}, // inside first
		{nbCode("out", 2, 10, 0, 0), nbCode("in", 5, 6, 0, 0)}, // inside second
		{nbCode("in", 5, 6, 0, 0), nbCode("mid", 4, 8, 0, 0), nbCode("out", 2, 10, 0, 0)},
		{nbCode("x", 8, 9, 0, 0), nbCode("y", 2, 3, 0, 0), nbCode("z", 5, 5, 0, 0)}, // apart, out of order
		{nbCode("hi", 6, 9, 0, 0), nbCode("lo", 3, 7, 0, 0)},                        // lo's last lines shown above
	}
	for i, es := range sets {
		d := newDisk(map[string]string{"a": lines20()})
		m := New(d)
		m.Set(es)
		var keys []string
		for _, e := range es {
			keys = append(keys, e.Key)
		}
		nbOnce(t, m, d.docs["a"], keys, fmt.Sprintf("set %d", i))
		m.Close()
	}
}

// An out-of-order excerpt whose last lines the item above shows: the
// reader's typing at its last shown line keeps the lines below it (the
// counts do not shrink to the clip: view.Window.Below).
func TestNBAttackSuffixClipKeepsCountsOnTyping(t *testing.T) {
	r := newRevRig(t, map[string]string{"a": lines20()}, nbCode("hi", 6, 9, 0, 0), nbCode("lo", 3, 7, 0, 0))
	lv := r.m.lives["lo"]
	w, _ := lv.window(r.d.docs["a"].Buf.Snapshot())
	if w.First != 2 || w.Last != 4 || w.Below != 2 {
		t.Fatalf("lo: %+v, want lines 3-5 shown, 2 below shown above", w)
	}
	b, a := lv.X.Context()
	r.caretAt("lo", "a", 4, 2) // end of l5, lo's last shown line
	r.sf.Type("x")
	r.frame()
	r.sf.Type("\ny")
	r.frame()
	if b2, a2 := lv.X.Context(); b2 != b || a2 != a {
		t.Fatalf("lo's counts moved from %d,%d to %d,%d on typing in its last shown line", b, a, b2, a2)
	}
	if f, l, _ := lv.lines(r.d.docs["a"].Buf.Snapshot()); f != 2 || l != 7 {
		t.Fatalf("lo's own lines after typing: %d-%d, want 3-8 (l3..l7 and the new line)", f+1, l+1)
	}
	nbOnce(t, r.m, r.d.docs["a"], []string{"hi", "lo"}, "after typing")
}

var nbLabel = regexp.MustCompile(`⋯ (\d+) lines? · unfold`)

// nbLabelOf is the "N lines" a folded head says (-1: none).
func nbLabelOf(m *MB, key string) int {
	id, _ := m.ID(key)
	s := m.Snapshot()
	for i := range s.Len() {
		if it := s.Item(i); it.ID == id && it.Head != nil {
			for _, c := range it.Head.Cells {
				if g := nbLabel.FindStringSubmatch(c.Text); g != nil {
					n, _ := strconv.Atoi(g[1])
					return n
				}
			}
		}
	}
	return -1
}

// Random excerpts of one file, in random order, each under its own head,
// some folded, with an agent's edits between: what is unfolded shows every
// line once, and a folded head's "N lines" is what its excerpt shows when
// that head alone is unfolded (counted again after each edit: Recount).
func TestNBAttackRandomFoldsAndClip(t *testing.T) {
	for seed := range 60 {
		rnd := rand.New(rand.NewSource(int64(seed)))
		d := newDisk(map[string]string{"a": lines20()})
		m := New(d)
		m.Edges = rnd.Intn(2) == 0
		var es []Entry
		var keys, heads []string
		n := 2 + rnd.Intn(4)
		for i := range n {
			f := 1 + rnd.Intn(18)
			l := f + rnd.Intn(4)
			k := fmt.Sprintf("x%d", i)
			h := "h" + k
			es = append(es, Entry{Key: h, Head: &view.HeadRow{Kind: view.HeadFile}, Of: k}, nbCode(k, f, min(l, 20), rnd.Intn(3), rnd.Intn(3)))
			keys, heads = append(keys, k), append(heads, h)
		}
		m.Set(es)
		doc := d.docs["a"]
		for step := range 8 {
			// fold or unfold a random head
			h := heads[rnd.Intn(len(heads))]
			hid, _ := m.ID(h)
			m.FoldHead(hid)
			var open []string
			for i, k := range keys {
				if !m.folded[heads[i]] {
					open = append(open, k)
				}
			}
			what := fmt.Sprintf("seed %d step %d (folded %v)", seed, step, m.folded)
			nbOnce(t, m, doc, open, what)
			for i, hk := range heads {
				if !m.folded[hk] {
					continue
				}
				want := nbLabelOf(m, hk)
				hidN, _ := m.ID(hk)
				m.FoldHead(hidN) // unfold it alone
				id, _ := m.ID(keys[i])
				got := 0
				if f, l, ok := m.Shown(id, doc.Buf.Snapshot()); ok {
					got = l - f + 1
				}
				m.FoldHead(hidN)
				if want != got {
					t.Fatalf("%s: head %s says %d lines, unfolded its excerpt shows %d", what, hk, want, got)
				}
			}
			// an agent's lines somewhere, then the frame's Recount
			snap := doc.Buf.Snapshot()
			ln := rnd.Intn(snap.Text().LineCount())
			off := snap.Text().LineStart(ln)
			cs, err := change.New(snap.Text().Len(), change.Replace{Start: off, End: off, Text: strings.Repeat("n\n", 1+rnd.Intn(3))})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			m.Recount()
			for i, hk := range heads {
				if !m.folded[hk] {
					continue
				}
				id, _ := m.ID(keys[i])
				lv := m.lives[keys[i]]
				if got, want := nbLabelOf(m, hk), lv.shownLines(doc.Buf.Snapshot()); got != want {
					t.Fatalf("seed %d step %d after an agent's edit: head %s says %d lines, its excerpt has %d (item %d)", seed, step, hk, got, want, id)
				}
			}
		}
		m.Close()
	}
}

// Folding the first of two overlapping excerpts, then an edit inside it
// (another writer's, and an undo of it): the folded count follows, and the
// next excerpt shows what the folded one no longer shows.
func TestNBAttackFoldFirstThenEditInside(t *testing.T) {
	d := newDisk(map[string]string{"a": lines20()})
	m := New(d)
	defer m.Close()
	m.Set([]Entry{
		{Key: "h1", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "x1"}, nbCode("x1", 2, 5, 0, 0),
		{Key: "h2", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "x2"}, nbCode("x2", 4, 7, 0, 0),
	})
	h1, _ := m.ID("h1")
	m.FoldHead(h1)
	if n := nbLabelOf(m, "h1"); n != 4 {
		t.Fatalf("folded x1 says %d lines, want 4", n)
	}
	doc := d.docs["a"]
	nbOnce(t, m, doc, []string{"x2"}, "x1 folded")
	snap := doc.Buf.Snapshot()
	off := snap.Text().LineStart(2)
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: off, End: off, Text: "n1\nn2\n"})
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !m.Recount() {
		t.Fatal("Recount did not build after an edit inside a folded excerpt")
	}
	if n := nbLabelOf(m, "h1"); n != 6 {
		t.Fatalf("folded x1 says %d lines after 2 lines put inside, want 6", n)
	}
	nbOnce(t, m, doc, []string{"x2"}, "x1 folded, after the edit")
	// the edit taken back (an undo in the file's tab is such an edit)
	snap = doc.Buf.Snapshot()
	cs, _ = change.New(snap.Text().Len(), change.Replace{Start: off, End: off + len("n1\nn2\n")})
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	m.Recount()
	if n := nbLabelOf(m, "h1"); n != 4 {
		t.Fatalf("folded x1 says %d lines after the lines went again, want 4", n)
	}
	m.FoldHead(h1)
	nbOnce(t, m, doc, []string{"x1", "x2"}, "unfolded")
}

// Three overlapping excerpts, the middle folded: the others show every
// line they have once, and the middle's count is what it shows unfolded.
func TestNBAttackFoldMiddleOfThree(t *testing.T) {
	d := newDisk(map[string]string{"a": lines20()})
	m := New(d)
	defer m.Close()
	m.Set([]Entry{
		{Key: "h1", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "x1"}, nbCode("x1", 2, 6, 0, 0),
		{Key: "h2", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "x2"}, nbCode("x2", 4, 9, 0, 0),
		{Key: "h3", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "x3"}, nbCode("x3", 7, 11, 0, 0),
	})
	h2, _ := m.ID("h2")
	m.FoldHead(h2)
	doc := d.docs["a"]
	nbOnce(t, m, doc, []string{"x1", "x3"}, "middle folded")
	if n := nbLabelOf(m, "h2"); n != 3 { // 7-9: 4-6 are x1's
		t.Fatalf("folded middle says %d lines, want 3 (lines 7-9)", n)
	}
}

// A copy promoted to live whose read then fails shows the failure, and no
// copy of the older text stays behind; the copy is let go.
func TestNBAttackFailedPromotionLetsTheCopyGo(t *testing.T) {
	d := newDisk(map[string]string{"a": "a1\n", "b": "b1\n"})
	m := New(d)
	m.MaxFiles = 1
	defer m.Close()
	m.Set([]Entry{code("a", "a", 1, 1), code("b", "b", 1, 1)})
	delete(d.texts, "b")
	bid, _ := m.ID("b")
	m.Seen([]view.ItemID{bid})
	m.Rebuild()
	if st, _ := m.State("b"); st != Failed {
		t.Fatalf("b is %v, want failed", st)
	}
	if m.copies["b"] != nil {
		t.Fatal("the copy of b is kept after its read failed")
	}
	if _, copies := m.Counts(); copies != 1 { // a's: b, seen, went first in line
		t.Fatalf("Counts says %d copies, want 1 (a)", copies)
	}
	// loading is not failing: an item whose file is being read keeps its copy
	d2 := newDisk(map[string]string{"a": "a1\n", "b": "b1\n"})
	l := &loadingDisk{fakeDisk: d2, loading: map[string]bool{}}
	m2 := New(l)
	m2.MaxFiles = 1
	defer m2.Close()
	m2.Set([]Entry{code("a", "a", 1, 1), code("b", "b", 1, 1)})
	l.loading["b"] = true
	bid, _ = m2.ID("b")
	m2.Seen([]view.ItemID{bid})
	m2.Rebuild()
	if st, why := m2.State("b"); st != Copy || !strings.Contains(why, "loading") {
		t.Fatalf("b being read is %v (%q), want its copy kept, not live yet", st, why)
	}
}

type loadingDisk struct {
	*fakeDisk
	loading map[string]bool
}

func (l *loadingDisk) Acquire(p string) (*view.Document, error) {
	if l.loading[p] {
		return nil, ErrLoading
	}
	return l.fakeDisk.Acquire(p)
}

// A copy shows the tab's text: a file opened in a tab with no edits goes
// first in line for the cap (Promote builds it live), and a copy whose
// file's tab text differs from it (the disk moved since) is read again.
func TestNBAttackOpenTabPromotes(t *testing.T) {
	d := newDisk(map[string]string{"a": "a1\n", "b": "b1\n"})
	m := New(d)
	m.MaxFiles = 1
	defer m.Close()
	m.Set([]Entry{code("a", "a", 1, 1), code("b", "b", 1, 1)})
	if st, _ := m.State("b"); st != Copy {
		t.Fatalf("b is %v, want a copy", st)
	}
	if m.Promote() {
		t.Fatal("Promote built with nothing open")
	}
	// the person opens b in a tab
	if _, err := d.Acquire("b"); err != nil {
		t.Fatal(err)
	}
	d.tabs["b"] = true
	if !m.Promote() {
		t.Fatal("b opened in a tab: Promote did not build")
	}
	if st, _ := m.State("b"); st != Live {
		t.Fatalf("b open in a tab is %v, want live", st)
	}
	if st, _ := m.State("a"); st != Copy {
		t.Fatalf("a is %v, want a copy (the cap is one file)", st)
	}
	if m.Promote() {
		t.Fatal("Promote builds again with nothing changed")
	}
	// a second file opened too: two open, cap one; the one past it stays a
	// copy, and Promote does not build every frame for it
	d.tabs["a"] = true
	d.docs["a"] = view.NewDocument("a1 changed on disk\n", buffer.Options{})
	if !m.Promote() {
		t.Fatal("a's tab text is not its copy's: Promote did not read it again")
	}
	for range 3 {
		if m.Promote() {
			t.Fatal("Promote builds every frame for a file past the cap")
		}
	}
}

// Carry: a copy's place carried into the tab's text, past lines put above
// it, and through non-ASCII and CRLF text.
func TestNBAttackCarry(t *testing.T) {
	from := "α\nβ\r\nγ target\nδ\n"
	to := "new\nnew2\nα\nβ\r\nγ target\nδ\n"
	off := strings.Index(from, "γ")
	if got := Carry(from, to, off); got != strings.Index(to, "γ") {
		t.Fatalf("Carry = %d, want %d", got, strings.Index(to, "γ"))
	}
	if got := Carry(from, from, off); got != off {
		t.Fatalf("Carry over the same text moved: %d", got)
	}
	if got := Carry(from, "", off); got != 0 {
		t.Fatalf("Carry into nothing = %d", got)
	}
}

// Round 2: the second excerpt grown up around the first (merged: the first
// "shown below"), typed in among the first's lines, then undone with the
// view's undo and shrunk back: every line once at each step, the typing
// gone, and the first shows its own lines again.
func TestNBAttack2GrowMergeThenUndo(t *testing.T) {
	r := newRevRig(t, map[string]string{"a": lines20()}, nbCode("x1", 4, 5, 0, 0), nbCode("x2", 10, 11, 0, 0))
	r.l.ViewUndo = true
	r.m.Say = nil
	doc := r.d.docs["a"]
	keys := []string{"x1", "x2"}
	x2 := r.id("x2")
	for range 2 {
		r.m.ExpandItem(x2, true)
		r.frame()
	}
	if w := r.windowOf("x1"); !w.Hide {
		t.Fatalf("x1 after x2 grew around it: %+v, want hidden", w)
	}
	nbOnce(t, r.m, doc, keys, "merged")
	r.caretAt("x2", "a", 4, 2) // in l5, x1's line, shown by x2
	r.sf.Type("Q")
	r.frame()
	if !strings.Contains(doc.Buf.Snapshot().Text().String(), "l5Q") {
		t.Fatalf("typing did not land: %q", doc.Buf.Snapshot().Text().String())
	}
	nbOnce(t, r.m, doc, keys, "typed")
	for i := 0; i < 2 && strings.Contains(doc.Buf.Snapshot().Text().String(), "Q"); i++ {
		r.sf.Send(port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd})
		r.frame()
	}
	if strings.Contains(doc.Buf.Snapshot().Text().String(), "Q") {
		t.Fatal("undo in the view did not take the typing back")
	}
	nbOnce(t, r.m, doc, keys, "undone")
	for range 4 {
		r.m.ShrinkItem(x2)
		r.frame()
	}
	if w := r.windowOf("x1"); w.Hide || w.First != 3 || w.Last != 4 {
		t.Fatalf("x1 after x2 shrank back: %+v, want lines 4-5", w)
	}
	nbOnce(t, r.m, doc, keys, "shrunk back")
}
