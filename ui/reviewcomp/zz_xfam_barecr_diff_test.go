package reviewcomp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamBareCRBeforeCRLFFalseDiff: raw base "a\r\r\nb\n" has three
// bytetext lines ("a\r", "\r\n", "b\n"). Removing only the empty CRLF line
// leaves "a\rb\n", where line 1 ("a\r") is unchanged. Because lfOnly strips
// the CR of "\r\n" into "a\r\nb\n", bytetext.New inside diffFile fuses the
// lone CR with the following LF into a single CRLF line and falsely paints
// the untouched "a\r" as both removed and added.
func TestZZXfamBareCRBeforeCRLFFalseDiff(t *testing.T) {
	rawBase := []byte("a\r\r\nb\n")
	rawNow := []byte("a\rb\n")

	var ft fileTint
	if !ft.setBase(rawBase) {
		t.Fatal("premise: setBase rejected valid UTF-8 base")
	}
	doc := view.NewDocument(string(rawNow), buffer.Options{})
	t.Cleanup(doc.Close)

	res := diffFile(context.Background(), ft.base, ft.baseBOM, ft.baseCRs, doc.Buf.Snapshot(), tintSyncCost)
	if res == nil {
		t.Fatal("premise: diffFile returned nil")
	}
	if len(res.spans) != 0 {
		t.Errorf("untouched \"a\\r\" painted as added spans %v, want none (only the empty CRLF line was removed)", res.spans)
	}
	if len(res.blocks) != 1 || len(res.blocks[0].Lines) != 1 || res.blocks[0].Lines[0] != "" {
		var got [][]string
		for _, b := range res.blocks {
			got = append(got, b.Lines)
		}
		t.Errorf("removed rows %q, want single empty row [[\"\"]] for the deleted CRLF line", got)
	}
}

// TestZZXfamBareCRBeforeCRLFBaseLineOffAndOpenRemovedBaseFails: when a base
// file contains "\r\r\n" (two bytetext lines: a lone-CR line and an empty
// CRLF line) above a tall (>200 rows) removed LF hunk, lfOnly collapses
// "\r\r\n" to "\r\n", so bytetext.New inside diffFile computes BaseLine off
// by -1 for the hunk. BaseBlock.RowRange (and comments.AddBase) report 1-based
// base line 207 for the last removed line ("l205"), but OpenRemovedBase(id,
// snap, 207, 207) checks BaseLine+1..BaseLine+len(Lines) = 2..206 and fails
// to open the cut run.
func TestZZXfamBareCRBeforeCRLFBaseLineOffAndOpenRemovedBaseFails(t *testing.T) {
	var oldB strings.Builder
	oldB.WriteString("a\r\r\n") // 2 bytetext lines: line 1 "a\r", line 2 "\r\n"
	for i := 1; i <= 205; i++ {
		fmt.Fprintf(&oldB, "l%03d\n", i) // 1-based lines 3..207
	}
	oldSrc := oldB.String()
	newSrc := "a\r\r\nkept\n"

	doc := buildReviewDocWithDeletes(t, map[string]string{"f.txt": oldSrc}, map[string]string{"f.txt": newSrc})
	dLive := view.NewDocument(newSrc, buffer.Options{})
	t.Cleanup(dLive.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": dLive}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Update(doc, opts)
	settle(t, src, doc, opts)

	snap := src.Current()
	items := findFileTextItems(snap, "f.txt")
	if len(items) != 1 || items[0].Text.Doc == nil {
		t.Fatalf("premise: expected 1 live text item for f.txt, got %d", len(items))
	}
	id := items[0].ID
	bs := dLive.Buf.Snapshot()
	win, ok := items[0].Text.Window(bs)
	if !ok {
		t.Fatal("premise: window unavailable")
	}
	if len(win.Blocks) != 2 || !win.Blocks[1].Note {
		t.Fatalf("premise: expected cut removed block + note, got %d blocks", len(win.Blocks))
	}

	// Verify BaseBlock.RowRange says row 0 ("l001") is 0-based line 2 (1-based line 3),
	// so the 205th row ("l205") is 1-based line 207.
	blks := snap.BaseBlocks(id, bs)
	if len(blks) != 1 {
		t.Fatalf("premise: expected 1 BaseBlock, got %d", len(blks))
	}
	_, _, first, _, ok := blks[0].RowRange(0, 0)
	if !ok || first != 2 {
		t.Fatalf("premise: RowRange(0,0) first=%d ok=%v, want 2 (0-based line 3)", first, ok)
	}
	lastBaseLine := first + 1 + 205 - 1 // 207 (1-based line of "l205")

	if !src.OpenRemovedBase(id, bs, lastBaseLine, lastBaseLine) {
		t.Errorf("OpenRemovedBase(id, snap, %d, %d) = false, want true (diffFile BaseLine off by -1 after \\r\\r\\n)", lastBaseLine, lastBaseLine)
	}
}
