package reviewcomp

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// The section row's box (the front, 2026-12-02): the file and item boxes'
// cell, drawn first on the row (listed after the name and chevron, which
// the row's readers find by place), pressing the section's bulk mark
// (ActMarkLane, as the "mark section" button did); ticked when the row's
// own counts say every item of the section is; on a hidden section's row
// too.

// laneHeads is the index of each section row of s.
func laneHeads(s *Snapshot) []int {
	var out []int
	for i := 0; i < s.Len(); i++ {
		if h := s.Item(i).Head; h != nil && h.Kind == view.HeadLane {
			out = append(out, i)
		}
	}
	return out
}

// laneBox is the box the section row at i shows now: its one box.
func laneBox(t *testing.T, s *Snapshot, i int) view.HeadCell {
	t.Helper()
	h := s.Item(i).Head
	var box []view.HeadCell
	for _, c := range h.Cells {
		if c.Role == view.CellMark {
			box = append(box, c)
		}
	}
	if len(box) != 1 {
		t.Fatalf("the section row has %d boxes: %+v", len(box), h.Cells)
	}
	return box[0]
}

// TestSectionTickBoxReplacesTheButton: the section row has a box, pressing
// the section's ActMarkLane, its title still first in its cells, and no
// "mark section" button; it ticks when the last item is ticked (by a patch, and
// by a build), and opens again when one is un-ticked.
func TestSectionTickBoxReplacesTheButton(t *testing.T) {
	const n = 3
	sess, bufs := tickSession(t, n)
	src := New(bufs)
	t.Cleanup(src.Close)
	s := src.Update(sess.Doc(), Options{})
	ls := laneHeads(s)
	if len(ls) != 1 {
		t.Fatalf("want one section row, got %d", len(ls))
	}
	sec := sess.Doc().Items[0].Section()
	box := laneBox(t, s, ls[0])
	if want := ActMarkLane + strconv.Itoa(int(sec)); box.Action != want || box.Mark != view.MarkOpen {
		t.Fatalf("section box: %+v; want open, pressing %q", box, want)
	}
	h := s.Item(ls[0]).Head
	if h.Cells[0].Role != view.CellTitle || h.Cells[0].Text != sec.String() {
		t.Fatalf("the section's title is not its first cell: %+v", h.Cells)
	}
	for _, c := range h.Cells {
		if c.Role == view.CellButton {
			t.Errorf("the section row still has a button: %+v", c)
		}
	}
	items := sess.Doc().Items
	for k := 0; k < n-1; k++ {
		if err := sess.Mark(items[k].Content); err != nil {
			t.Fatal(err)
		}
		patchTo(t, src, sess)
		if box := laneBox(t, src.Current(), ls[0]); box.Mark != view.MarkOpen {
			t.Fatalf("%d of %d ticked: section box %v, want open", k+1, n, box.Mark)
		}
	}
	if err := sess.Mark(items[n-1].Content); err != nil {
		t.Fatal(err)
	}
	patchTo(t, src, sess)
	s = src.Current()
	if box := laneBox(t, s, ls[0]); box.Mark != view.MarkDone {
		t.Fatalf("every item ticked: section box %v, want done", box.Mark)
	}
	// a frame's ask of the row allocates nothing: the box comes from the
	// row's counts, set at the patch
	if a := testing.AllocsPerRun(20, func() { s.Item(ls[0]) }); a != 0 {
		t.Errorf("a frame's ask of the section row allocated %v times", a)
	}
	if box := laneBox(t, New(bufs).Update(sess.Doc(), Options{}), ls[0]); box.Mark != view.MarkDone {
		t.Fatalf("built whole: section box %v, want done", box.Mark)
	}
	if err := sess.Unmark(sess.Doc().Items[1].Content); err != nil {
		t.Fatal(err)
	}
	patchTo(t, src, sess)
	if box := laneBox(t, src.Current(), ls[0]); box.Mark != view.MarkOpen {
		t.Fatalf("an item un-ticked: section box %v, want open", box.Mark)
	}
}

// TestSectionTickOpensWhileATickedItemChanged: the section row already
// counts a ticked item changed since (sectionNow: lapsed, not reviewed), so
// its box opens with its count, unlike the file's box (the file-tick
// fallback), which stays until the save.
func TestSectionTickOpensWhileATickedItemChanged(t *testing.T) {
	sess, bufs := tickSession(t, 2)
	src := New(bufs)
	t.Cleanup(src.Close)
	var all []reviewdoc.ContentID
	for _, it := range sess.Doc().Items {
		all = append(all, it.Content)
	}
	if _, err := sess.MarkAll(all); err != nil {
		t.Fatal(err)
	}
	s := src.Update(sess.Doc(), Options{})
	l := laneHeads(s)[0]
	if box := laneBox(t, s, l); box.Mark != view.MarkDone {
		t.Fatalf("all ticked: section box %v, want done", box.Mark)
	}
	vd := bufs.docs["f.txt"]
	bs := vd.Buf.Snapshot()
	at := strings.Index(bs.Text().String(), "changed 15")
	if at < 0 {
		t.Fatal("premise: no second change in the buffer")
	}
	ch, err := change.New(bs.Text().Len(), change.Replace{Start: at, End: at, Text: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	h := s.Item(l).Head
	if h.Done != 1 || h.Lapsed != 1 {
		t.Fatalf("premise: the row counts %d done, %d lapsed; want 1, 1", h.Done, h.Lapsed)
	}
	if box := laneBox(t, s, l); box.Mark != view.MarkOpen {
		t.Fatalf("a ticked item changed since: section box %v, want open", box.Mark)
	}
	var dim string
	for _, c := range h.Cells {
		if c.Role == view.CellDim {
			dim = c.Text
		}
	}
	if dim != "1 of 2 reviewed" {
		t.Errorf("the row's count says %q, want %q", dim, "1 of 2 reviewed")
	}
}

// TestSectionMarkFromCounts: the box from the row's counts alone. An item
// that cannot be ticked is never counted reviewed, so the box stays open
// (it is never "blocked": the row holds no count of those); a section with
// no counted items (only rows outside the count, R117) is blocked.
func TestSectionMarkFromCounts(t *testing.T) {
	for _, c := range []struct {
		done, items int
		want        view.MarkState
	}{
		{0, 0, view.MarkBlocked},
		{0, 3, view.MarkOpen},
		{2, 3, view.MarkOpen}, // the third cannot be ticked, or is not yet
		{3, 3, view.MarkDone},
	} {
		if got := sectionMark(c.done, c.items); got != c.want {
			t.Errorf("sectionMark(%d, %d) = %v, want %v", c.done, c.items, got, c.want)
		}
	}
}

// TestSectionTickOnAHiddenRow: a hidden section's row (Options.Hide) has
// its box too, after its name and chevron (the cells hide-sections reads
// by place), with its words; the box ticks when every item of the hidden
// section is, by a patch as by a build, and the row stays one row.
func TestSectionTickOnAHiddenRow(t *testing.T) {
	f := newHideFixture(t, 3)
	gen := Hidden(0).With(reviewdoc.SectionGenerated, true)
	o := hideOpts(gen)
	src := New(f.bufs)
	t.Cleanup(src.Close)
	src.Update(f.sess.Doc(), o)
	patch := func() { // patchTo, hiding what o hides
		t.Helper()
		doc := f.sess.Doc()
		rows, end, ok := doc.Since(src.Current().Doc.Gen())
		if !ok || !src.Patch(doc, o, Change{Rows: rows, Tail: end}) {
			t.Fatalf("patch refused (since %v): %s", ok, src.Refusal())
		}
	}
	row := func() (string, *view.HeadRow, int) {
		s := src.Current()
		for _, i := range s.LaneHeads() {
			if h := s.Item(i).Head; h.Cells[0].Text == reviewdoc.SectionGenerated.String() {
				w, _ := sectionRow(s, reviewdoc.SectionGenerated)
				return w, h, i
			}
		}
		t.Fatal("no Generated row")
		return "", nil, 0
	}
	words, h, i := row()
	if h.Cells[1].Role != view.CellFold || !h.Folded || !strings.HasSuffix(words, "hidden") {
		t.Fatalf("premise: the Generated row is not hidden: %q %+v", words, h.Cells)
	}
	box := laneBox(t, src.Current(), i)
	if want := ActMarkLane + strconv.Itoa(int(reviewdoc.SectionGenerated)); box.Action != want || box.Mark != view.MarkOpen {
		t.Fatalf("the hidden row's box: %+v; want open, pressing %q", box, want)
	}
	var cs []reviewdoc.ContentID
	for _, it := range f.sess.Doc().Items {
		if it.Section() == reviewdoc.SectionGenerated {
			cs = append(cs, it.Content)
		}
	}
	if len(cs) < 2 {
		t.Fatalf("premise: %d generated items", len(cs))
	}
	if _, err := f.sess.MarkAll(cs[:len(cs)-1]); err != nil {
		t.Fatal(err)
	}
	patch()
	if _, _, i = row(); laneBox(t, src.Current(), i).Mark != view.MarkOpen {
		t.Fatal("all but one hidden item ticked: the box is ticked")
	}
	if err := f.sess.Mark(cs[len(cs)-1]); err != nil {
		t.Fatal(err)
	}
	patch()
	w2, _, i := row()
	if laneBox(t, src.Current(), i).Mark != view.MarkDone {
		t.Fatal("every hidden item ticked: the box is not")
	}
	if w2 != words {
		t.Fatalf("the hidden row's words changed with its tick: %q, were %q", w2, words)
	}
	whole := New(f.bufs)
	t.Cleanup(whole.Close)
	whole.Update(f.sess.Doc(), o)
	if got, want := dumpShown(src.Current()), dumpShown(whole.Current()); got != want {
		t.Fatalf("patched differs from built whole\npatched:\n%s\nwhole:\n%s", got, want)
	}
}
