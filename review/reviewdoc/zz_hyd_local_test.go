package reviewdoc

import (
	"path/filepath"
	"testing"
	"time"
)

// TestZZHydOverlappingByteRangesBulkMarkIsLinear tests Claim (1): bulk-marking
// all items of one big file costs linear in its items when marks/items have
// overlapping byte ranges (e.g. one wide range [0, EndMax] overlapping K small
// items in the same file).
func TestZZHydOverlappingByteRangesBulkMarkIsLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("wall-clock growth: scripts/check full (manager, 2026-11-26); counted in TestZZSpans*")
	}
	var dur [2]time.Duration
	sizes := []int{250, 2000}
	for i, k := range sizes {
		l := revOneBigFile(t, k)
		dur[i] = time.Hour
		for try := 0; try < 2; try++ {
			st := NewMemStore()
			s := growthOpen(t, st, l)
			// Seed one lapsed mark on the same file whose byte range spans the
			// entire file [0, 1<<30], overlapping every item in the file.
			d := s.Doc()
			if len(d.Items) == 0 {
				t.Fatal("no items")
			}
			first := d.Items[0]
			pl := first.place()
			pl.Hunks = true
			pl.Start = 0
			pl.End = 1 << 30
			wide := Mark{
				Scope:   d.Scope,
				Content: ContentID{0xfa, 0xce, byte(i)},
				Place:   pl,
				Title:   first.Header.Title,
				At:      time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC),
			}
			if err := st.Put(wide); err != nil {
				t.Fatal(err)
			}
			if err := s.Reload(l); err != nil {
				t.Fatal(err)
			}
			var all []ContentID
			for _, it := range s.Doc().Items {
				all = append(all, it.Content)
			}
			t0 := time.Now()
			if _, err := s.MarkAll(all); err != nil {
				t.Fatal(err)
			}
			if el := time.Since(t0); el < dur[i] {
				dur[i] = el
			}
		}
	}
	r := float64(dur[1]) / float64(dur[0])
	t.Logf("bulk mark with overlapping wide mark, 250 -> 2000 items: %v -> %v (%.2fx)", dur[0], dur[1], r)
	if r > 16 {
		t.Fatalf("bulk mark with overlapping byte ranges: %.1fx time for 8x items (%v -> %v); quadratic, not linear", r, dur[0], dur[1])
	}
}

// TestZZHydBulkMarkThenUnmarkHalfOneFile checks bulk mark followed immediately
// by unmarking half the items in one file (correctness + state + store).
func TestZZHydBulkMarkThenUnmarkHalfOneFile(t *testing.T) {
	const k = 200
	l := revOneBigFile(t, k)
	path := filepath.Join(t.TempDir(), "marks.json")
	fs := NewFileStore(path)
	s := growthOpen(t, fs, l)

	items := s.Doc().Items
	all := make([]ContentID, len(items))
	for i, it := range items {
		all[i] = it.Content
	}
	if _, err := s.MarkAll(all); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(items); i += 2 {
		if err := s.Unmark(items[i].Content); err != nil {
			t.Fatal(err)
		}
	}
	if err := fs.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	d := s.Doc()
	if d.Progress().Reviewed != len(items)/2 || d.Progress().Unreviewed != len(items)-len(items)/2 {
		t.Fatalf("progress after unmarking half = %+v", d.Progress())
	}
	got, err := NewFileStore(path).Marks(d.Scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(items)-len(items)/2 {
		t.Fatalf("stored marks = %d, want %d", len(got), len(items)-len(items)/2)
	}
}

// TestZZHydOldFoldMarkNeverRemovedBySameCall checks Claim (2): an old fold mark
// (Repeat != 0) with the same ContentID as the item being marked is replaced,
// never removed by the same Mark or MarkAll call that put it.
func TestZZHydOldFoldMarkNeverRemovedBySameCall(t *testing.T) {
	l := revOneBigFile(t, 2)
	st := NewMemStore()
	s := growthOpen(t, st, l)
	d := s.Doc()
	if len(d.Items) < 2 {
		t.Fatalf("items = %d, want >= 2", len(d.Items))
	}
	it := d.Items[0]
	// Seed an old fold mark with the SAME ContentID as it.
	if err := st.Put(Mark{
		Scope:   d.Scope,
		Content: it.Content,
		Old:     it.Old,
		New:     it.New,
		Place:   it.place(),
		Repeat:  ContentID{0xaa},
		Title:   it.Header.Title,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(l); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkAll([]ContentID{it.Content}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Marks(d.Scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Content != it.Content || got[0].FromFold() {
		t.Fatalf("after MarkAll, stored marks = %+v, want 1 non-fold mark for %x", got, it.Content[:4])
	}
}
