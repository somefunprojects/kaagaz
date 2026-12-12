package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// R117 A follow-up (the last review's note 1): an item paints the removed
// runs of its neighbours that fall in its context lines, so one base line
// can be painted by several items. A comment on it has its home (BaseHome:
// its mark, the jump to it) in the item whose own change removed it, not
// the first item that happens to paint it.
func TestBaseHomePrefersTheOwnItem(t *testing.T) {
	text := func(side string) string {
		ls := make([]string, 20)
		for i := range ls {
			ls[i] = "body" + string(rune('A'+i))
		}
		ls[0], ls[9], ls[10], ls[11] = "first "+side, "target "+side, "second "+side, ""
		ls[13], ls[15], ls[19] = "twin "+side, "twin "+side, "last "+side
		return strings.Join(ls, "\n") + "\n"
	}
	base := text("old")
	doc, vd, bufs := buildReviewDocSplit(t, "m.txt", base, text("new"), false)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(tintTheme()))
	snap, buf := src.Current(), vd.Buf.Snapshot()
	// Expand the preceding item (lines 10-11) downward via Show-more so its
	// context reaches base line 14 (default context stops at neighbouring items).
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.Doc != vd {
			continue
		}
		if win, ok := it.Text.Window(buf); ok && win.First <= 9 && win.Last >= 10 {
			src.Grow(it.ID, 0, 2)
			break
		}
	}
	off := strings.Index(base, "twin old") // base line 14: twin 1
	var own view.ItemID
	painters := 0
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.Doc != vd {
			continue
		}
		for _, b := range snap.BaseBlocks(it.ID, buf) {
			if _, ok := b.RowOf(off); ok {
				painters++
				if b.Key < keyRemoved {
					own = it.ID
				}
			}
		}
	}
	if own == 0 || painters < 2 {
		t.Fatalf("premise: base line 14 painted by %d items, its own item %d", painters, own)
	}
	if id, ok := snap.BaseHome("m.txt", off); !ok || id != own {
		t.Errorf("BaseHome of base line 14 = (%d, %v), want its own item %d (painted by %d items)", id, ok, own, painters)
	}
}
