package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// TestZZCRLFBaseHomeCutDisagreesAcrossEnsureDoc checks Open Question (d):
// cutBytesEnd scans for '\n' so it accounts for "\r\n", while baseRows and
// BaseBlock.RowOf advance by len(r)+1 (ignoring '\r'). On a 205-line deleted
// CRLF file (cut to 10 shown rows), BaseHome on line 10 returns (id, true)
// before EnsureDoc and (0, false) after EnsureDoc.
func TestZZCRLFBaseHomeCutDisagreesAcrossEnsureDoc(t *testing.T) {
	var b strings.Builder
	for ln := 1; ln <= tintRemovedMax+5; ln++ {
		fmt.Fprintf(&b, "l%03d\r\n", ln)
	}
	oldText := b.String()
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"gone.txt": oldText},
		map[string]string{"gone.txt": "\x00gone"},
	)
	src := New(&memBuffers{docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	snap := src.Update(doc, Options{MaxFiles: 64})

	items := findFileTextItems(snap, "gone.txt")
	if len(items) != 1 || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: expected 1 deferred deleted copy for gone.txt, got %d", len(items))
	}
	off10 := strings.Index(oldText, "l010")
	idBefore, before := snap.BaseHome("gone.txt", off10)
	if items[0].Text.EnsureDoc() == nil {
		t.Fatal("premise: EnsureDoc returned nil")
	}
	idAfter, after := snap.BaseHome("gone.txt", off10)
	if !before || !after || idBefore != idAfter {
		t.Errorf("BaseHome(gone.txt, line 10 of 205-line CRLF deleted file) disagreed across EnsureDoc: before=(%v,%v), after=(%v,%v); want both (id, true)",
			idBefore, before, idAfter, after)
	}
}

// TestZZCRLFBaseBlocksRowRangeHomeAndKeepWhole checks Open Question (d) on
// live CRLF removed runs:
//   - BaseBlock.RowRange hardcodes "\n" so it returns ok=false on any CRLF removed line.
//   - BaseBlock.RowOf adds len(r)+1 per row, so BaseHome returns false for tail lines of
//     a CRLF removed run.
//   - keepWhole calls baseRows (len(r)+1 per row), passing a truncated [start, end) to
//     KeepRemoved, so a comment near the end of a >200-line CRLF removed run is wrongly cut.
func TestZZCRLFBaseBlocksRowRangeHomeAndKeepWhole(t *testing.T) {
	makeCRLF := func(prefix string, n int) string {
		var b strings.Builder
		for ln := 1; ln <= n; ln++ {
			fmt.Fprintf(&b, "%s line %03d\r\n", prefix, ln)
		}
		return b.String()
	}

	t.Run("live_20_crlf_removed_rowrange_and_basehome", func(t *testing.T) {
		oldText := "keep0\r\n" + makeCRLF("rem", 20) + "keep1\r\n"
		newText := "keep0\r\nreplaced\r\nkeep1\r\n"
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldText, newText, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{Context: 3})

		items := findFileTextItems(snap, "f.txt")
		if len(items) != 1 {
			t.Fatalf("premise: expected 1 live item, got %d", len(items))
		}
		blks := snap.BaseBlocks(items[0].ID, vd.Buf.Snapshot())
		if len(blks) != 1 {
			t.Fatalf("premise: expected 1 base block, got %d", len(blks))
		}
		if _, _, _, _, ok := blks[0].RowRange(0, 0); !ok {
			t.Errorf("BaseBlock.RowRange(0, 0) returned false on CRLF removed line")
		}
		off20 := strings.Index(oldText, "rem line 020")
		if _, ok := snap.BaseHome("f.txt", off20); !ok {
			t.Errorf("BaseHome(f.txt, line 20 of 20-line CRLF removed run) = false, want true")
		}
	})

	t.Run("keepWhole_205_crlf_removed_comment_on_line_200", func(t *testing.T) {
		oldText := "keep0\r\n" + makeCRLF("rem", 205) + "keep1\r\n"
		newText := "keep0\r\nreplaced\r\nkeep1\r\n"
		off200 := strings.Index(oldText, "rem line 200")
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldText, newText, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		src.KeepRemoved = func(path string, start, end int) bool {
			return path == "f.txt" && off200 >= start && off200 < end
		}
		snap := src.Update(doc, Options{Context: 3})
		items := findFileTextItems(snap, "f.txt")
		if len(items) != 1 {
			t.Fatalf("premise: expected 1 live item, got %d", len(items))
		}
		win, ok := items[0].Text.Window(vd.Buf.Snapshot())
		if !ok || len(win.Blocks) == 0 {
			t.Fatal("premise: no window blocks")
		}
		if len(win.Blocks[0].Lines) != 205 {
			t.Errorf("205-line CRLF removed run with comment on line 200 was cut to %d lines, want 205", len(win.Blocks[0].Lines))
		}
	})
}
