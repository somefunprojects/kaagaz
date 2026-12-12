package reviewdoc

import (
	"path/filepath"
	"testing"
	"time"
)

// Finding (BIG): marking an item reviewed when the store holds an old lapsed
// fold mark with the same ContentID (Mark.Repeat != 0, pre-R37) silently
// deletes the brand-new mark. Session.record writes the new mark, then scans
// the pre-mark document's marks near the item's place, sees the old fold mark
// (which did not apply in the pre-mark document), decides it is superseded,
// and deletes that ContentID from both the store and the session.
func TestZZNeonMarkingItemWithOldFoldMarkLosesTheNewMark(t *testing.T) {
	for _, via := range []string{"Mark", "MarkAll"} { // R115: MarkShown is gone
		t.Run(via, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "marks.json")
			st := flushed(t, NewFileStore(path))
			l := equivScene(t, 42, 0, false)
			s0, err := Open(st, l, Options{})
			if err != nil {
				t.Fatal(err)
			}
			it := s0.Doc().Items[0]
			oldFold := newMark(s0.Doc(), it, time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC))
			oldFold.Repeat = ContentID{9}
			if err := st.Put(oldFold); err != nil {
				t.Fatal(err)
			}
			if err := st.Flush(5 * time.Second); err != nil {
				t.Fatal(err)
			}

			s, err := Open(st, l, Options{})
			if err != nil {
				t.Fatal(err)
			}
			got, ok := s.Doc().Item(it.Content)
			if !ok || got.State != Lapsed || len(got.Lapsed) != 1 {
				t.Fatalf("premise: want item Lapsed with 1 fold mark, got ok=%v state=%v lapsed=%d", ok, got.State, len(got.Lapsed))
			}

			switch via {
			case "Mark":
				if err := s.Mark(it.Content); err != nil {
					t.Fatalf("Mark: %v", err)
				}
			case "MarkAll":
				n, err := s.MarkAll([]ContentID{it.Content})
				if err != nil {
					t.Fatalf("MarkAll: %v", err)
				}
				if n != 1 {
					t.Fatalf("MarkAll count = %d, want 1", n)
				}
			}

			after, _ := s.Doc().Item(it.Content)
			if after.State != Reviewed {
				t.Fatalf("after %s, item state is %v (mark=%v, lapsed=%d), want Reviewed: the new mark was silently deleted",
					via, after.State, after.Mark != nil, len(after.Lapsed))
			}
			if err := st.Flush(5 * time.Second); err != nil {
				t.Fatal(err)
			}
			s2, err := Open(NewFileStore(path), l, Options{})
			if err != nil {
				t.Fatal(err)
			}
			reopened, _ := s2.Doc().Item(it.Content)
			if reopened.State != Reviewed {
				t.Fatalf("after restart, item state is %v, want Reviewed", reopened.State)
			}
		})
	}
}
