package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// The file head's box (the owner's ask: "mark file could be the same tick
// box ... like it's for individual diffs"): the item's box, first in the
// head, pressing ActMarkFile; ticked when the file's bulk mark has nothing
// left to tick.

// tickSession is a review of one file of n items (a line changed every
// tenth), opened in a session, and the file's buffers.
func tickSession(t *testing.T, n int) (*reviewdoc.Session, *memBuffers) {
	t.Helper()
	var a, b strings.Builder
	for i := 0; i < 10*n; i++ {
		fmt.Fprintf(&a, "line %d\n", i)
		if i%10 == 5 {
			fmt.Fprintf(&b, "changed %d\n", i)
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	root := t.TempDir()
	p := filepath.Join(root, "f.txt")
	if err := os.WriteFile(p, []byte(a.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	baseID := gitCommitBase(t, root)
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(sess.Doc().Items); got != n {
		t.Fatalf("premise: want %d items, got %d", n, got)
	}
	vd := view.NewDocument(b.String(), buffer.Options{})
	t.Cleanup(vd.Close)
	return sess, &memBuffers{docs: map[string]*view.Document{"f.txt": vd}}
}

// fileHeads is the index of each file head of s.
func fileHeads(s *Snapshot) []int {
	var out []int
	for i := 0; i < s.Len(); i++ {
		if h := s.Item(i).Head; h != nil && h.Kind == view.HeadFile {
			out = append(out, i)
		}
	}
	return out
}

// fileBox is the box the file head at i shows now.
func fileBox(t *testing.T, s *Snapshot, i int) view.HeadCell {
	t.Helper()
	h := s.Item(i).Head
	if len(h.Cells) == 0 || h.Cells[0].Role != view.CellMark {
		t.Fatalf("the file head's first cell is not a box: %+v", h.Cells)
	}
	return h.Cells[0]
}

// patchTo shows the session's document now in src by a patch (as the code
// view does after a mark), failing if it is refused.
func patchTo(t *testing.T, src *Source, sess *reviewdoc.Session) {
	t.Helper()
	doc := sess.Doc()
	rows, tail, ok := doc.Since(src.Current().Doc.Gen())
	if !ok {
		t.Fatal("premise: the marks are not a Since of the shown document")
	}
	if !src.Patch(doc, Options{}, Change{Rows: rows, Tail: tail}) {
		t.Fatalf("patch refused: %s", src.Refusal())
	}
}

// TestFileTickBoxReplacesTheButton: the file head has the items' box (the
// same cell: role, action, look) first, and no "mark file" button.
func TestFileTickBoxReplacesTheButton(t *testing.T) {
	sess, bufs := tickSession(t, 1)
	src := New(bufs)
	t.Cleanup(src.Close)
	s := src.Update(sess.Doc(), Options{})
	hs := fileHeads(s)
	if len(hs) != 1 {
		t.Fatalf("want one file head, got %d", len(hs))
	}
	box := fileBox(t, s, hs[0])
	if box.Action != ActMarkFile || box.Mark != view.MarkOpen {
		t.Fatalf("file box: %+v; want open, pressing %q", box, ActMarkFile)
	}
	for _, c := range s.Item(hs[0]).Head.Cells {
		if c.Role == view.CellButton {
			t.Errorf("the file head still has a button: %+v", c)
		}
	}
	// one item, ticked: the file's box is
	if err := sess.Mark(sess.Doc().Items[0].Content); err != nil {
		t.Fatal(err)
	}
	patchTo(t, src, sess)
	if box := fileBox(t, src.Current(), hs[0]); box.Mark != view.MarkDone {
		t.Fatalf("one item ticked: file box %v, want done", box.Mark)
	}
	// and a build of it says the same
	if box := fileBox(t, New(bufs).Update(sess.Doc(), Options{}), hs[0]); box.Mark != view.MarkDone {
		t.Fatalf("built whole: file box %v, want done", box.Mark)
	}
}

// TestFileTickFollowsTheLastItem: a file of 2,500 items (625 segments)
// ticks its box when its last item is ticked by hand, a patch of that
// item's segment alone; un-ticking any item un-ticks it. Some ticked is
// not ticked.
func TestFileTickFollowsTheLastItem(t *testing.T) {
	const n = 2500
	sess, bufs := tickSession(t, n)
	src := New(bufs)
	t.Cleanup(src.Close)
	doc := sess.Doc()
	var all []reviewdoc.ContentID
	for _, it := range doc.Items[:n-1] {
		all = append(all, it.Content)
	}
	if _, err := sess.MarkAll(all); err != nil {
		t.Fatal(err)
	}
	s := src.Update(sess.Doc(), Options{})
	h := fileHeads(s)[0]
	if box := fileBox(t, s, h); box.Mark != view.MarkOpen {
		t.Fatalf("%d of %d ticked: file box %v, want open", n-1, n, box.Mark)
	}
	last := sess.Doc().Items[n-1].Content
	if err := sess.Mark(last); err != nil {
		t.Fatal(err)
	}
	patchTo(t, src, sess)
	s = src.Current()
	if box := fileBox(t, s, h); box.Mark != view.MarkDone {
		t.Fatalf("the last item ticked by hand: file box %v, want done", box.Mark)
	}
	// a frame's ask of the ticked head allocates nothing (no pass over the
	// file's items by the document: the box was set at the patch)
	if a := testing.AllocsPerRun(20, func() { s.Item(h) }); a != 0 {
		t.Errorf("a frame's ask of the file head allocated %v times", a)
	}
	if err := sess.Unmark(sess.Doc().Items[3].Content); err != nil {
		t.Fatal(err)
	}
	patchTo(t, src, sess)
	if box := fileBox(t, src.Current(), h); box.Mark != view.MarkOpen {
		t.Fatalf("an item un-ticked: file box %v, want open", box.Mark)
	}
}

// TestFileTickStaysWhileATickedItemChanged: the fallback, stated. A file
// whose items are all ticked keeps its box done while one of them has
// unsaved edits (that item's own box says changed, R115): the box follows
// the marks, set at a build or patch, and no frame goes over the file's
// items to look for drift. The save lapses the tick and opens it.
func TestFileTickStaysWhileATickedItemChanged(t *testing.T) {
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
	h := fileHeads(s)[0]
	if box := fileBox(t, s, h); box.Mark != view.MarkDone {
		t.Fatalf("all ticked: file box %v, want done", box.Mark)
	}
	vd := bufs.docs["f.txt"]
	text := vd.Buf.Snapshot().Text().String()
	at := strings.Index(text, "changed 15")
	if at < 0 {
		t.Fatal("premise: no second change in the buffer")
	}
	bs := vd.Buf.Snapshot()
	ch, err := change.New(bs.Text().Len(), change.Replace{Start: at, End: at, Text: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	if !s.Drifted(all[1]) {
		t.Fatal("premise: the edited item did not drift")
	}
	if box := fileBox(t, s, h); box.Mark != view.MarkDone {
		t.Fatalf("a ticked item changed since, unsaved: file box %v, want done (the fallback)", box.Mark)
	}
}
