package comments

import (
	"errors"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// TakeDrafts moves drafts with their ids and places, once: taking again
// (after a journal failure, or twice) never doubles one, and a sent comment
// never moves.
func TestTakeDraftsOnceWithPlaces(t *testing.T) {
	text := strings.Repeat("line of code\n", 20)
	from, _ := OpenBook(&MemJournal{}, Options{})
	j := &MemJournal{}
	to, _ := OpenBook(j, Options{})
	buf := buffer.New(rope.FromString(text), buffer.Options{})
	if _, err := from.Attach("a.go", buf); err != nil {
		t.Fatal(err)
	}
	sent, _ := from.Add("a.go", Selection{Start: 0, End: 4}, "sent one", Human)
	if _, err := from.Seal(SealOptions{}); err != nil {
		t.Fatal(err)
	}
	d1, _ := from.Add("a.go", Selection{Start: 13, End: 17}, "draft one", Human)
	d2, _ := from.Add("a.go", Selection{Start: 26, End: 30}, "draft two", Human)
	if err := from.SetExcluded(d2.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := from.Checkpoint("a.go", nil); err != nil {
		t.Fatal(err)
	}
	if err := from.Detach("a.go"); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("disk full")
	n := 0
	j.FailAppend = func([]byte) error {
		if n++; n == 2 {
			return boom
		}
		return nil
	}
	took, err := to.TakeDrafts(from)
	if !errors.Is(err, boom) || len(took) != 1 {
		t.Fatalf("first take: %v %v", took, err)
	}
	j.FailAppend = nil
	took, err = to.TakeDrafts(from)
	if err != nil || len(took) != 1 || took[0] != d2.ID {
		t.Fatalf("second take: %v %v", took, err)
	}
	if took, err := to.TakeDrafts(from); err != nil || len(took) != 0 {
		t.Fatalf("third take: %v %v", took, err)
	}
	if _, ok := to.Get(sent.ID); ok {
		t.Fatal("a sent comment moved")
	}
	if _, err := to.Attach("a.go", buf); err != nil {
		t.Fatal(err)
	}
	ds := to.Draft()
	if len(ds) != 2 || ds[0].ID != d1.ID || ds[1].ID != d2.ID || !ds[1].Excluded {
		t.Fatalf("drafts: %+v", ds)
	}
	if v, _ := to.Get(d1.ID); v.Start != 13 || v.End != 17 || v.Status != Current {
		t.Fatalf("draft one placed at %d-%d %s", v.Start, v.End, v.Status)
	}
	// It replays: the journal holds them whole.
	again, err := OpenBook(j, Options{})
	if err != nil || len(again.Draft()) != 2 {
		t.Fatalf("replay: %v %d", err, len(again.Draft()))
	}
}
