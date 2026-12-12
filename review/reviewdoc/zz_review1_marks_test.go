package reviewdoc

import (
	"errors"
	"testing"
)

// Review 1, marks.

// P4: a lapsed mark "is attached to every current item at the same place
// [...], which then has state Lapsed, or listed in the *LapsedRow if there
// is none. [...] It leaves the store only by the user's act: Session.Mark,
// once every item it is attached to has been marked, or Session.Dismiss."
//
// A lapsed mark attached only to an item that is already reviewed breaks
// each part: the item stays Reviewed, there is no LapsedRow, Progress
// counts a lapsed mark that no item is counted for (Lapsed 1, LapsedItems
// 0) and reports Done, and Session.Mark of the one item it is attached to
// never removes it, although that item is marked.
//
// How it happens with plain edits: one reviewed hunk is replaced by two
// smaller ones (the old mark is shown on both), the reader marks one, the
// agent reverts the other.
func TestReview1_LapsedMarkOnAReviewedItemIsStuckAndUncounted(t *testing.T) {
	base := tree{"f.go": []byte("l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n")}
	whole := tree{"f.go": []byte("A1\nA2\nA3\nA4\nA5\nA6\nA7\nA8\nA9\nA10\n")}
	split := tree{"f.go": []byte("B1\nB2\nB3\nl4\nl5\nl6\nl7\nB8\nB9\nB10\n")}
	head := tree{"f.go": []byte("B1\nB2\nB3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n")}

	store := NewMemStore()
	s := session(t, store, base, whole, Options{})
	if err := s.Mark(s.Doc().Items[0].Content); err != nil {
		t.Fatal(err)
	}
	d := reload(t, s, base, split)
	if len(d.Items) != 2 || d.Items[0].State != Lapsed || d.Items[1].State != Lapsed {
		t.Fatalf("test premise: want two lapsed items, got %d", len(d.Items))
	}
	if err := s.Mark(d.Items[0].Content); err != nil {
		t.Fatal(err)
	}
	d = reload(t, s, base, head)
	if len(d.Items) != 1 || len(d.Marks) != 2 {
		t.Fatalf("test premise: want one item and two stored marks, got %d and %d", len(d.Items), len(d.Marks))
	}
	it, p := d.Items[0], d.Progress()
	if p.Lapsed != 1 {
		t.Fatalf("test premise: %d lapsed marks", p.Lapsed)
	}

	lapsedRow := false
	for _, row := range d.Rows {
		if _, ok := row.(*LapsedRow); ok {
			lapsedRow = true
		}
	}
	if it.State != Lapsed && !lapsedRow {
		t.Errorf("a lapsed mark is stored, but the item it is attached to has state %q and there is no lapsed row", it.State)
	}
	if p.Lapsed > 0 && p.LapsedItems == 0 && !lapsedRow {
		t.Errorf("progress %q: %d lapsed mark, on %d items and in no lapsed row", p, p.Lapsed, p.LapsedItems)
	}
	// Every item the lapsed mark is attached to has been marked. Marking
	// it (again) is the act P4 names; the mark must leave the store.
	if err := s.Mark(it.Content); err != nil {
		t.Fatal(err)
	}
	if left, _ := store.Marks(d.Scope); len(left) != 1 {
		t.Errorf("%d marks stored after every item at the lapsed mark's place was marked; want 1 (%q)",
			len(left), s.Doc().Progress())
	}
}

// P5 is headed "marks only for what was shown", and ErrNotShown says "no
// item with that content is shown". An item folded into a placeholder is
// not shown: the reader sees "… 3 items collapsed". Session.Mark records a
// mark for it all the same, so a client (or a bulk action on a placeholder)
// can mark content that was never on screen.
func TestReview1_CollapsedItemCanBeMarked(t *testing.T) {
	s := session(t, NewMemStore(), fixedBase(), fixedTarget(), Options{Collapse: func(*Item) bool { return true }})
	d := s.Doc()
	var hidden *Item
	for _, row := range d.Rows {
		switch row := row.(type) {
		case *ItemRow:
			t.Fatalf("test premise: %s is expanded", row.Item.Header.Title)
		case *Placeholder:
			for _, it := range row.Items {
				if hidden == nil && it.Unmarkable == "" {
					hidden = it
				}
			}
		}
	}
	if hidden == nil {
		t.Fatal("test premise: no collapsed item")
	}
	err := s.Mark(hidden.Content)
	if !errors.Is(err, ErrNotShown) {
		t.Errorf("Mark of a collapsed item (%s, none of its bytes are in any row's text): err = %v, want ErrNotShown",
			hidden.Header.Title, err)
	}
	if p := s.Doc().Progress(); p.Reviewed != 0 {
		t.Errorf("progress %q with every item collapsed", p)
	}
}
