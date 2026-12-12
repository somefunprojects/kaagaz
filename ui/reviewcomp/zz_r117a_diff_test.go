package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (Open Question #1): R117 A promises "An EOL-only or BOM-only change
// paints no line and puts a badge on the file header." In project.go, an
// EOL-only change has pt.EndsKept() == false (so bind/tintFor never runs), and
// a BOM-only change has causesOf == "hidden characters" (so bind returns early
// before tintFor). Neither creates a fileTint nor badges the file header.
func TestZZR117AEOLAndBOMOnlyBadgeAndNoLines(t *testing.T) {
	cases := []struct {
		name      string
		oldText   string
		newText   string
		wantBadge string
	}{
		{"eol_only", "a\r\nb\r\nc\r\n", "a\nb\nc\n", "line endings changed"},
		{"bom_only", "\xef\xbb\xbfa\nb\nc\n", "a\nb\nc\n", "byte order mark changed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, vd, bufs := buildReviewDocSplit(t, "f.txt", tc.oldText, tc.newText, false)
			src := New(bufs)
			t.Cleanup(src.Close)
			opts := tintOpts(tintTheme())
			src.Update(doc, opts)
			if names := src.SettleTints(); len(names) > 0 {
				src.Patch(doc, opts, Change{Tail: -1, Names: names})
			}

			snap := src.Current()
			hasBadge := false
			var fileHeadTexts []string
			for i := range snap.Len() {
				it := snap.Item(i)
				if it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadFile {
					for _, c := range it.Head.Cells {
						fileHeadTexts = append(fileHeadTexts, c.Text)
						if c.Text == tc.wantBadge {
							hasBadge = true
						}
					}
				}
			}
			if !hasBadge {
				t.Errorf("%s: file header missing badge %q (cells=%q, hasTint=%v)",
					tc.name, tc.wantBadge, fileHeadTexts, src.tints[vd] != nil)
			}
		})
	}
}

// BIG (Open Question #4): tintRemoved matches own blocks by
// (o.Line == b.Line && slices.Equal(o.Lines, b.Lines)) without checking
// o.BaseLine == b.BaseLine. When an edit moves focus 0 (removed base line 0)
// onto the buffer line where diffFile paints an identical removed line from
// base line 2, tintRemoved emits own[0] (Key: 1, BaseLine: 0) instead of
// b (Key: keyRemoved+2, BaseLine: 2). BaseBlocks then resolves Key: 1 to
// base line 0 (byte 0) instead of base line 2.
func TestZZR117ABaseCommentWrongBaseLine(t *testing.T) {
	oldSrc := "X\nmid\nX\nend\n"
	newSrc := "Y\nmid\nX\nend\n"
	doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(tintTheme()))

	// Move Y below mid while restoring base line 0 ("X") and replacing base line 2 ("X"):
	// Insert "X\nmid\n" before "Y\n", then delete "mid\nX\n" after "Y\n".
	// Focus 0 still spans "Y\n" (now at buffer line 2), while diffFile removes base line 2 ("X").
	s0 := vd.Buf.Snapshot()
	cs1, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: 0, Text: "X\nmid\n"})
	if err != nil {
		t.Fatal(err)
	}
	e1, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs1})
	if err != nil {
		t.Fatal(err)
	}
	s1 := vd.Buf.Snapshot()
	afterY := strings.Index(s1.Text().String(), "Y\n") + len("Y\n")
	cs2, err := change.New(s1.Text().Len(), change.Replace{Start: afterY, End: afterY + len("mid\nX\n"), Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: e1.Rev, Changes: cs2}); err != nil {
		t.Fatal(err)
	}
	snapBuf := vd.Buf.Snapshot()
	if snapBuf.Text().String() != "X\nmid\nY\nend\n" {
		t.Fatalf("premise: unexpected buffer text %q", snapBuf.Text().String())
	}

	snap := src.Current()
	var live view.Item
	for i := range snap.Len() {
		if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == vd {
			live = it
			break
		}
	}
	if live.Text == nil {
		t.Fatal("premise: live item not found")
	}
	win, ok := live.Text.Window(snapBuf)
	if !ok || len(win.Blocks) != 1 {
		t.Fatalf("premise: expected 1 removed block, got ok=%v blocks=%+v", ok, win.Blocks)
	}
	painted := win.Blocks[0]
	// Find the BaseBlock matching the painted block's Key (as ui/basecomments.go:386 does).
	var found *BaseBlock
	for _, b := range snap.BaseBlocks(live.ID, snapBuf) {
		if b.Key == painted.Key {
			bb := b
			found = &bb
			break
		}
	}
	if found == nil {
		t.Fatalf("premise: no BaseBlock for painted Key=%d", painted.Key)
	}
	_, _, first, _, ok := found.RowRange(0, 0)
	if !ok {
		t.Fatalf("premise: RowRange failed on %+v", found)
	}
	if first != 2 {
		t.Fatalf("comment on removed row above Y bound to 0-based base line %d (block Key=%d BaseLine=%d), want base line 2",
			first, painted.Key, painted.BaseLine)
	}
}

// BIG (Open Question #4): BaseBlocks includes diff-painted removed rows via
// paintedBlocks so a user can comment on a line removed after load, but
// Snapshot.BaseHome only checks lv.Old (load-time focuses) and returns false.
// As a result, placeless() treats the comment as unplaced and jumpToBase says
// "(no longer removed)" even though the removed row is painted in the pane.
func TestZZR117ABaseHomeMissingPaintedRemoved(t *testing.T) {
	oldSrc := "l0\nold1\nl2\nl3_will_delete\nl4\n"
	newSrc := "l0\nnew1\nl2\nl3_will_delete\nl4\n"
	doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(tintTheme()))

	// Delete "l3_will_delete\n" after load (within the excerpt's context window).
	s0 := vd.Buf.Snapshot()
	off := strings.Index(s0.Text().String(), "l3_will_delete\n")
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("l3_will_delete\n"), Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	snap := src.Current()
	snapBuf := vd.Buf.Snapshot()
	var live view.Item
	for i := range snap.Len() {
		if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == vd {
			live = it
			break
		}
	}
	if live.Text == nil {
		t.Fatal("premise: live item not found")
	}

	// Verify BaseBlocks finds the newly-removed row (so beginBaseComment creates a comment on it).
	baseOff := strings.Index(oldSrc, "l3_will_delete\n")
	var blk *BaseBlock
	for _, b := range snap.BaseBlocks(live.ID, snapBuf) {
		if b.Start == baseOff {
			bb := b
			blk = &bb
			break
		}
	}
	if blk == nil {
		t.Fatalf("premise: BaseBlocks missing newly-removed block at baseOff=%d (blocks=%+v)", baseOff, snap.BaseBlocks(live.ID, snapBuf))
	}
	start, _, _, _, ok := blk.RowRange(0, 0)
	if !ok {
		t.Fatal("premise: RowRange failed on newly-removed block")
	}

	// BaseHome must find the item painting that removed row.
	if id, ok := snap.BaseHome(blk.Path, start); !ok || id != live.ID {
		t.Fatalf("BaseHome(%q, %d) = (%d, %v), want (%d, true) for painted removed row",
			blk.Path, start, id, ok, live.ID)
	}
}

// SMALL (Open Question #4): After undoing a load-known change back to base so
// tintRemoved paints 0 removed rows (win.Blocks is empty), BaseBlocks and
// BaseHome still unconditionally report lv.Old from the load, leaving open
// base comment boxes floating over live code and BaseHome claiming the line is
// still removed.
func TestZZR117ABaseBlocksStaleAfterUndo(t *testing.T) {
	oldSrc := "l0\nold1\nl2\n"
	newSrc := "l0\nnew1\nl2\n"
	doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(tintTheme()))

	// Undo back to exact base (oldSrc): no removed rows are painted.
	s0 := vd.Buf.Snapshot()
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: s0.Text().Len(), Text: oldSrc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	snapBuf := vd.Buf.Snapshot()
	snap := src.Current()
	var live view.Item
	for i := range snap.Len() {
		if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == vd {
			live = it
			break
		}
	}
	if live.Text == nil {
		t.Fatal("premise: live item not found")
	}
	win, ok := live.Text.Window(snapBuf)
	if !ok || len(win.Blocks) != 0 {
		t.Fatalf("premise: expected 0 painted removed blocks after undo to base, got ok=%v blocks=%+v", ok, win.Blocks)
	}
	if bs := snap.BaseBlocks(live.ID, snapBuf); len(bs) != 0 {
		t.Fatalf("BaseBlocks still returned %d stale block(s) after undo removed all painted removed rows: %+v", len(bs), bs)
	}
}
