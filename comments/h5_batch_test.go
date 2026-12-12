package comments

import (
	"strings"
	"testing"
)

// h5: twenty drafts at the limit seal into one batch, every body whole (a
// batch has no total cap; a route with a smaller bound refuses it, never
// cuts it).
func TestH5BatchOfDraftsAtTheLimit(t *testing.T) {
	b, err := OpenBook(&MemJournal{}, testOptions())
	ok(t, err)
	buf := newBuf(strings.Repeat("line\n", 40))
	_, err = b.Attach("a.go", buf)
	ok(t, err)
	for i := range 20 {
		body := strings.Repeat(string(rune('a'+i)), MaxText)
		_, err := b.Add("a.go", sel(buf, i*5, i*5+4), body, Human)
		ok(t, err)
	}
	bt, err := b.Seal(SealOptions{})
	ok(t, err)
	if len(bt.Items) != 20 {
		t.Fatalf("%d items", len(bt.Items))
	}
	total := 0
	for i, it := range bt.Items {
		if len(it.Body) != MaxText || it.Body[0] != byte('a'+i) {
			t.Fatalf("item %d: %d bytes", i, len(it.Body))
		}
		total += len(it.Body)
	}
	if total <= 1<<20 {
		t.Fatalf("total %d: the attack wants more than a 1 MiB frame", total)
	}
}
