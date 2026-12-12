package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// R117 A follow-up (the last review's note 3): a tall removed run opened
// ("⋯ N more removed lines" pressed) stays open across a reload of the same
// base, also with no git reader (the tint made again for the reload's
// change, its base bytes the same).
func TestOpenRemovedRunStaysOpenOverReload(t *testing.T) {
	gone := strings.Repeat("gone\n", 300)
	old, now := map[string]string{"f.txt": "a\n" + gone + "z\n"}, map[string]string{"f.txt": "a\nz\n"}
	doc1, doc2 := buildReviewDocMulti(t, old, now, false), buildReviewDocMulti(t, old, now, false)
	vd := view.NewDocument(now["f.txt"], buffer.Options{})
	t.Cleanup(vd.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": vd}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme()) // no Base reader: the tint is keyed by the change set's entry
	src.Update(doc1, opts)
	var id view.ItemID
	snap := src.Current()
	for i := range snap.Len() {
		if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == vd {
			id = it.ID
		}
	}
	rows := func() (shown int, note uint64) {
		t.Helper()
		w, ok := windowOf(t, src.Current(), vd)
		if !ok {
			t.Fatal("no window")
		}
		for _, b := range w.Blocks {
			if b.Note {
				note = b.Key
			} else if len(b.Lines) > 0 && b.Lines[0] == "gone" {
				shown = len(b.Lines)
			}
		}
		return
	}
	n, note := rows()
	if id == 0 || n != tintRemovedShown || note == 0 {
		t.Fatalf("premise: the run cut (%d rows, note key %d, item %d)", n, note, id)
	}
	if !src.OpenRemoved(id, note) {
		t.Fatal("premise: the note row is not the run's control")
	}
	if n, note := rows(); n != 300 || note != 0 {
		t.Fatalf("premise: opened, %d rows painted, note %d", n, note)
	}
	src.Update(doc2, opts) // the reload: the same base, a new change set
	if n, note := rows(); n != 300 || note != 0 {
		t.Errorf("after a reload of the same base the opened run paints %d rows (note %d), want all 300", n, note)
	}
}
