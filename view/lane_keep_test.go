package view

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// keepRig is two lists over the same excerpts of one document: kept keeps
// an item's ticks across an edit clear of its window (keepTicks), asked
// asks every item again as before. Their lanes must show the same ticks
// after every edit.
type keepRig struct {
	t             *testing.T
	doc           *Document
	kept, asked   *listHarness
	keptN, askN   int // Decor calls, per list
	key           int
	comments      []marker.ID
	folded        map[ItemID]bool
	keptI, askedI []Item
}

func newKeepRig(t *testing.T, n int) *keepRig {
	r := &keepRig{t: t, folded: map[ItemID]bool{}}
	r.doc = NewDocument(lines(12*n+4, "line"), buffer.Options{})
	t.Cleanup(r.doc.Close)
	mk := func(count *int) []Item {
		var items []Item
		for k := range n {
			at := 1 + 12*k // the first window starts at line 0, the last ends at the end
			if k == n-1 {
				at = 12*n + 2
			}
			it, x := excerptOf(t, ItemID(k+1), r.doc, offOfLine(r.doc, at+1), offOfLine(r.doc, at+2))
			it.Text.Moves = true
			it.Text.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
				*count++
				fs, ok := x.Focuses(snap)
				if !ok {
					return nil
				}
				var out []decor.Span
				for _, f := range fs {
					out = append(out, decor.Span{From: f.Start, To: f.End, Tick: decor.TickChange})
				}
				return out
			}
			items = append(items, headItem(ItemID(1000+k), HeadFile, HeadCell{Role: CellPath, Text: fmt.Sprintf("f%d", k)}), it)
		}
		return items
	}
	r.keptI, r.askedI = mk(&r.keptN), mk(&r.askN)
	r.kept, r.asked = newListHarness(t, r.keptI...), newListHarness(t, r.askedI...)
	r.asked.l.lane.noKeep = true
	for _, x := range []*listHarness{r.kept, r.asked} {
		x.H = 200
		x.l.LaneKey = func() any { return r.key }
		x.l.Marks = func(id ItemID, it *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
			return func(snap *buffer.Snapshot, from, to int) []decor.Mark {
				var out []decor.Mark
				for _, c := range r.comments {
					if m, ok := snap.Marker(c); ok && m.Start <= to && m.End >= from {
						out = append(out, decor.Mark{From: m.Start, To: m.End, Shape: decor.MarkRing, Color: x.l.Theme.NeedsYou, ID: "c"})
					}
				}
				return out
			}
		}
	}
	r.check("open")
	return r
}

// check frames both lists to rest and compares their lanes.
func (r *keepRig) check(when string) {
	r.t.Helper()
	for range 50 {
		r.kept.frame()
		r.asked.frame()
		if !r.kept.l.LaneSettling() && !r.asked.l.LaneSettling() {
			break
		}
	}
	a, b := r.kept.l.lane.ticks, r.asked.l.lane.ticks
	if len(b) == 0 {
		r.t.Fatalf("%s: premise: no ticks", when)
	}
	if !slices.Equal(a, b) {
		r.t.Fatalf("%s: kept ticks differ from asked:\nkept  %v\nasked %v", when, a, b)
	}
}

func (r *keepRig) apply(when string, edits ...change.Replace) {
	r.t.Helper()
	s := r.doc.Buf.Snapshot()
	cs, err := change.New(s.Text().Len(), edits...)
	if err != nil {
		r.t.Fatalf("%s: %v", when, err)
	}
	if _, err := r.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
		r.t.Fatalf("%s: %v", when, err)
	}
	r.check(when)
}

func (r *keepRig) reload() { // a new snapshot of the source: folds as r.folded says
	for _, p := range []struct {
		x  *listHarness
		is []Item
	}{{r.kept, r.keptI}, {r.asked, r.askedI}} {
		items := slices.Clone(p.is)
		for i := range items {
			items[i].Folded = r.folded[items[i].ID]
		}
		p.x.src.snap = &listSnap{items: items}
	}
}

// The lane keeps an item's ticks across an edit clear of its window and
// shows exactly the ticks asking every item again shows: typing at the
// first and the last line, between windows and in one, a line end next to
// a window, a 1,000-line paste and its undo, an agent's edit of several
// places, comments added and removed (the key), folds, a reload, and 300
// edits at random.
func TestListLaneKeepsTicksAsAskingDoes(t *testing.T) {
	r := newKeepRig(t, 40)
	txt := func() string { return r.doc.Buf.Snapshot().Text().String() }
	r.apply("type at the first line", change.Replace{Start: 0, End: 0, Text: "x"})
	end := len(txt())
	r.apply("type at the last line", change.Replace{Start: end - 1, End: end - 1, Text: "y"})
	base := r.keptN
	mid := offOfLine(r.doc, 12*20+7) // between windows
	for i := range 20 {
		r.apply(fmt.Sprintf("type between windows %d", i), change.Replace{Start: mid + i, End: mid + i, Text: "z"})
	}
	// (the items on screen paint with Decor too: a few a key)
	if got, all := r.keptN-base, r.askN; got > 3*20 || all < 20*40 {
		t.Fatalf("kept list asked Decor %d times for 20 keys clear of every window (asking list %d in all)", got, all)
	}
	in := offOfLine(r.doc, 12*10+3)
	r.apply("type in a window", change.Replace{Start: in, End: in, Text: "w\n"})
	// a line end next to a window: lines merged and split
	nl := offOfLine(r.doc, 12*15+1) - 1
	r.apply("merge the line above a window", change.Replace{Start: nl, End: nl + 1, Text: ""})
	r.apply("split it again", change.Replace{Start: nl, End: nl, Text: "\n"})
	// a 1,000-line paste between windows, and its undo
	p := offOfLine(r.doc, 12*5+8)
	paste := lines(1000, "pasted")
	r.apply("paste 1,000 lines", change.Replace{Start: p, End: p, Text: paste})
	r.apply("undo the paste", change.Replace{Start: p, End: p + len(paste), Text: ""})
	// an agent's edit of several places at once
	a1, a2, a3 := offOfLine(r.doc, 12*3+8), offOfLine(r.doc, 12*25+2), offOfLine(r.doc, 12*33+9)
	r.apply("agent edit", change.Replace{Start: a1, End: a1 + 3, Text: "AG\nENT\n"},
		change.Replace{Start: a2, End: a2 + 5, Text: ""}, change.Replace{Start: a3, End: a3, Text: "\n\n\n"})
	// comments added and removed: the key moves
	for _, at := range []int{12*7 + 2, 12*30 + 2} {
		o := offOfLine(r.doc, at)
		m, err := r.doc.Buf.AddMarker(marker.Spec{Start: o, End: o + 2})
		if err != nil {
			t.Fatal(err)
		}
		r.comments = append(r.comments, m.ID)
	}
	r.key++
	r.check("comments added")
	r.apply("type with comments", change.Replace{Start: mid, End: mid, Text: "q"})
	r.comments = r.comments[:1]
	r.key++
	r.check("a comment removed")
	// folds hide items; typing while folded; unfolded
	r.folded[5], r.folded[22] = true, true
	r.reload()
	r.check("folded")
	r.apply("type while folded", change.Replace{Start: mid, End: mid, Text: "f"})
	// a folded item's own window edited while hidden, lines added: asked again when shown
	w5, ok := r.keptI[9].Text.Window(r.doc.Buf.Snapshot()) // item 5's window
	if !ok || r.keptI[9].ID != 5 {
		t.Fatal("premise: item 5's window")
	}
	hid := offOfLine(r.doc, w5.First+1)
	r.apply("type in a folded window", change.Replace{Start: hid, End: hid, Text: "h\nh\n"})
	r.folded = map[ItemID]bool{}
	r.reload()
	r.check("unfolded")
	r.reload()
	r.apply("reload and type", change.Replace{Start: mid, End: mid, Text: "r"})
	// at random: inserts, deletes and replacements, with line ends
	rnd := rand.New(rand.NewSource(7))
	words := []string{"", "a", "\n", "b\nc", "\n\n", "longer text\n"}
	for i := range 300 {
		s := txt()
		a := rnd.Intn(len(s) + 1)
		b := min(len(s), a+rnd.Intn(3)*rnd.Intn(40))
		w := words[rnd.Intn(len(words))]
		if a == b && w == "" {
			w = "k"
		}
		r.apply(fmt.Sprintf("random %d (%d..%d %q)", i, a, b, w), change.Replace{Start: a, End: b, Text: w})
		if strings.Count(txt(), "\n") < 100 {
			break
		}
	}
}
