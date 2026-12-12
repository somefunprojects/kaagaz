package ui

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// memoFile is a file of n small funcs; changed, one line of each differs:
// n review items of one file whose context lines overlap.
func memoFile(n int, changed bool) string {
	var b strings.Builder
	b.WriteString("package gen\n\n")
	for i := range n {
		v := fmt.Sprintf("%d", i)
		if changed {
			v = fmt.Sprintf("%d + 7", i)
		}
		fmt.Fprintf(&b, "func G%02d() int {\n\tx := %s\n\treturn x\n}\n\n", i, v)
	}
	return b.String()
}

// The comment marks of the review's excerpts are the marks a fresh
// mapping of every excerpt's markers gives (mbuf.Index.HomeFresh), though
// Home now maps them once per snapshot (homeMemo): through comments added,
// removed, sent and orphaned between frames, an agent's edit, undo, a fold,
// an excerpt grown, the file's tab painted beside the review (two views of
// one document), a reload, a comment whose text is deleted, many comments
// on one line, and an older snapshot painted after a newer one.
func TestCommentMarksMemoExact(t *testing.T) {
	const path, n = "gen.go", 24
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{path: memoFile(n, false), "README.md": "memo\n"}); err != nil {
		t.Fatal(err)
	}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "README.md", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	r := &callRig{root: root, foldRig: foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}}
	t.Cleanup(func() { r.l.Close() })
	r.s.settle()
	r.write(map[string]string{path: memoFile(n, true)})
	r.w.Run(r.s.h, CmdReviewPane)
	r.w.Run(r.s.h, CmdReviewReload)
	r.waitItems(n)
	w := r.w

	tb := func() *tab {
		tb := w.tabs[path]
		if tb == nil {
			t.Fatal("premise: the file has no tab")
		}
		return tb
	}
	ids := func() []view.ItemID {
		var out []view.ItemID
		cur := w.ReviewComposite()
		for i := range cur.Len() {
			if it := cur.Item(i); it.Text != nil && it.Text.Path == path {
				out = append(out, it.ID)
			}
		}
		return out
	}
	// check compares, in snap (the head if nil), every item's marks and
	// every line's home with the fresh mapping; frames are painted first,
	// so the memo is warm from the paint.
	check := func(label string, snap *buffer.Snapshot, wantMarks bool) {
		t.Helper()
		r.frames()
		t := tb()
		if snap == nil {
			snap = t.doc.Buf.Snapshot()
		}
		cur := w.rv.code.src.Current()
		fresh := func(item view.ItemID) excerptIn {
			return func(snap *buffer.Snapshot, a, b int) (int, int, bool) {
				first, last := rangeLines(snap.Text(), a, b)
				id, wf, wl, ok := cur.HomeFresh(t.path, snap, first, last)
				return wf, wl, ok && id == item
			}
		}
		total, items := 0, 0
		end := snap.Text().Len()
		for _, id := range ids() {
			if cur.PathOf(id) != path {
				continue
			}
			items++
			got := w.marksOf(t, w.reviewExcerpt(t, id))(snap, 0, end)
			want := w.marksOf(t, fresh(id))(snap, 0, end)
			if !reflect.DeepEqual(got, want) {
				r.t.Fatalf("%s: item %v: marks %s, fresh %s", label, id, markStr(got), markStr(want))
			}
			total += len(got)
		}
		lines := snap.Text().LineCount()
		for first := 0; first < lines; first++ {
			for _, last := range []int{first, first + 3} {
				i1, f1, l1, ok1 := cur.Home(path, snap, first, last)
				i2, f2, l2, ok2 := cur.HomeFresh(path, snap, first, last)
				if i1 != i2 || f1 != f2 || l1 != l2 || ok1 != ok2 {
					r.t.Fatalf("%s: lines %d..%d: Home %v %d..%d %v, fresh %v %d..%d %v", label, first, last, i1, f1, l1, ok1, i2, f2, l2, ok2)
				}
			}
		}
		if items == 0 {
			cur := w.ReviewComposite()
			for i := range min(cur.Len(), 12) {
				it := cur.Item(i)
				if it.Text != nil {
					r.t.Logf("%d id %v kind %v path %q locked %q", i, it.ID, it.Kind, it.Text.Path, it.Text.Locked)
				} else {
					r.t.Logf("%d id %v kind %v", i, it.ID, it.Kind)
				}
			}
			r.t.Fatalf("%s: premise: no item of %s", label, path)
		}
		if wantMarks && total == 0 {
			r.t.Fatalf("%s: premise: no marks shown", label)
		}
	}
	add := func(first, last int, body string) comments.ID { // lines from 0
		t.Helper()
		snap := tb().doc.Buf.Snapshot()
		tx := snap.Text()
		a, b := tx.LineStart(first), tx.LineEnd(last)
		v, err := w.cfg.Book.Add(path, comments.Selection{Rev: uint64(snap.Rev()), Start: a, End: b, Quote: tx.Slice(a, b).String()}, body, comments.Human)
		if err != nil {
			t.Fatal(err)
		}
		w.bookChanged()
		return v.ID
	}
	edit := func(actor buffer.ActorID, start, end int, text string) {
		t.Helper()
		doc := tb().doc
		snap := doc.Buf.Snapshot()
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: start, End: end, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Buf.Apply(buffer.Tx{Actor: actor, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}
	lineOf := func(s string) int {
		tx := tb().doc.Buf.Snapshot().Text()
		i := strings.Index(tx.String(), s)
		if i < 0 {
			t.Fatalf("premise: no %q", s)
		}
		return tx.OffsetToPoint(i).Line
	}

	check("no comments", nil, false)
	// comments on every changed line and its neighbours, and many on one line
	var some []comments.ID
	for i := 0; i < n; i += 2 {
		ln := lineOf(fmt.Sprintf("x := %d + 7", i))
		some = append(some, add(ln, ln, "on the change"))
		add(ln-1, ln+1, "around it")
	}
	many := lineOf("x := 5 + 7")
	for k := range 7 {
		add(many, many+k%3, fmt.Sprintf("many %d", k))
	}
	check("comments", nil, true)

	// while scrolling: added, removed, sent, between frames
	r.s.frame()
	add(lineOf("func G03"), lineOf("func G03")+2, "added while scrolling")
	check("added", nil, true)
	if err := w.cfg.Book.Delete(some[0]); err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	check("removed", nil, true)
	if _, err := w.cfg.Book.Seal(comments.SealOptions{}); err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	check("sent", nil, true)

	// the file's tab painted too (two views of one document, its change marks)
	w.setFocus(r.s.h, paneLeft)
	check("tab painted", nil, true)
	w.setFocus(r.s.h, paneRight)

	// a comment whose text is deleted (orphaned), by the person
	gone := lineOf("x := 9 + 7")
	add(gone, gone, "to be deleted")
	tx := tb().doc.Buf.Snapshot().Text()
	old := tb().doc.Buf.Snapshot()
	edit(view.Human, tx.LineStart(gone), tx.LineEnd(gone), "")
	check("anchor text deleted", nil, true)
	check("an older snapshot after the newer", old, true)
	check("the head again", nil, true)

	// undo of it, then an agent's edit above everything
	if _, err := tb().doc.Hist.Undo(view.Human); err != nil {
		t.Fatal(err)
	}
	check("undo", nil, true)
	edit(view.Agent, 0, 0, "// agent\n// agent\n")
	check("agent edit", nil, true)

	// an excerpt grown (no new snapshot: the counts change) and shrunk
	first := ids()[3]
	if !w.rv.code.src.Grow(first, 4*mbuf.Step, 4*mbuf.Step) {
		t.Fatal("premise: the excerpt did not grow")
	}
	check("grown", nil, true)
	w.rv.code.src.Grow(first, -4*mbuf.Step, -4*mbuf.Step)
	check("shrunk", nil, true)

	// a fold hiding commented lines
	w.ReviewList().FocusItem(r.s.h, ids()[5])
	it := w.caretItem()
	if it == nil {
		t.Fatal("premise: no caret item")
	}
	c := it.Content
	w.Run(r.s.h, CmdFoldItem)
	if !w.rv.code.fold[c] {
		t.Fatalf("premise: the item did not fold: %q", w.Message())
	}
	check("folded", nil, true)

	// a reload: new excerpts, a new index
	if !tb().doc.Save(false) {
		t.Fatal("premise: the save failed")
	}
	w.Run(r.s.h, CmdReviewReload)
	r.s.until("the reloaded review", func() bool { return !w.Busy() })
	check("reloaded", nil, true)
}

func markStr(ms []decor.Mark) string {
	var b strings.Builder
	for _, m := range ms {
		fmt.Fprintf(&b, "[%d-%d %v %s] ", m.From, m.To, m.Shape, m.ID)
	}
	return b.String()
}
