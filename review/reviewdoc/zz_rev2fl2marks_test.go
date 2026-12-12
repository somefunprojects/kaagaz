package reviewdoc

// Review rev2-fl2-marks (fix-fl2-marks, ruling R55): Session.MarkAll's
// counts are what the strip says after a bulk mark ("N reviewed, M marked
// unread", or "stopped after N reviewed and M marked unread"); they must be
// the marks it recorded, no more and no fewer.

import (
	"errors"
	"testing"
)

// SMALL: a bulk list that names one item twice records one mark and counts
// one. (R115 restated: the receipt and the unread count are gone.)
func TestZZRev2FL2MarkAllCountsAnItemOnce(t *testing.T) {
	base := tree{"f.go": []byte("a\nb\nc\nd\ne\nf\ng\nh\n")}
	s := session(t, NewMemStore(), base, tree{"f.go": []byte("a\nB\nC\nD\nE\nF\nG\nh\n")}, Options{})
	d := s.Doc()
	if len(d.Items) != 1 {
		t.Fatalf("%d items", len(d.Items))
	}
	c := d.Items[0].Content
	n, err := s.MarkAll([]ContentID{c, c})
	if err != nil {
		t.Fatal(err)
	}
	if p := s.Doc().Progress(); n != 1 || n != p.Reviewed {
		t.Errorf("MarkAll says %d ticked; the document has %d reviewed", n, p.Reviewed)
	}
}

// rev2fl2PutOnly is a Store that is not a BatchStore and fails its Put after ok
// puts.
type rev2fl2PutOnly struct {
	mem *MemStore
	ok  int
}

func (s *rev2fl2PutOnly) Marks(scope string) ([]Mark, error) { return s.mem.Marks(scope) }
func (s *rev2fl2PutOnly) Delete(scope string, c ContentID) error {
	return s.mem.Delete(scope, c)
}

func (s *rev2fl2PutOnly) Put(m Mark) error {
	if s.ok == 0 {
		return errors.New("disk full")
	}
	s.ok--
	return s.mem.Put(m)
}

// SMALL: with a Store that is not a BatchStore, MarkAll puts the marks one
// at a time; when a later Put fails, the earlier marks stay recorded (the
// document shows them marked) yet MarkAll returns 0 reviewed and 0 marked
// unread, so the strip says "stopped after 0 reviewed and 0 marked unread"
// over items that are marked.
func TestZZRev2FL2MarkAllPartialWriteCounts(t *testing.T) {
	base := tree{"f.go": []byte("a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\nl\nm\nn\no\np\n")}
	store := &rev2fl2PutOnly{mem: NewMemStore(), ok: 1}
	s := session(t, store, base, tree{"f.go": []byte("a\nB\nc\nd\ne\nf\ng\nh\ni\nj\nk\nl\nm\nn\nO\np\n")}, Options{})
	d := s.Doc()
	if len(d.Items) < 2 {
		t.Fatalf("%d items, want 2", len(d.Items))
	}
	var bulk []ContentID
	for _, it := range d.Items {
		bulk = append(bulk, it.Content)
	}
	n, err := s.MarkAll(bulk)
	if err == nil {
		t.Fatal("the failed Put was not reported")
	}
	p := s.Doc().Progress()
	if n != p.Reviewed {
		t.Errorf("MarkAll says %d ticked (%v); the document has %d reviewed", n, err, p.Reviewed)
	}
}
