package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// crlf2CheckRows asks, of every row of every base block of item id: does
// RowRange(r, r) give the row's own bytes and terminator in the base file
// (what a comment on that removed row quotes), does RowOf agree on its
// first and last byte, and does BaseHome find it (jump to base).
func crlf2CheckRows(t *testing.T, snap *Snapshot, path string, blks []BaseBlock) (rows int) {
	t.Helper()
	for _, b := range blks {
		for r := range b.Rows {
			rows++
			start, end, _, _, ok := b.RowRange(r, r)
			if !ok {
				t.Errorf("block %d row %d %q: RowRange refused (comment on removed line refused)", b.Key, r, b.Rows[r])
				continue
			}
			got := string(b.Text[start:end])
			if !strings.HasPrefix(got, b.Rows[r]) || len(got)-len(b.Rows[r]) > 2 {
				t.Errorf("block %d row %d: RowRange quotes %q, want the row %q and its terminator", b.Key, r, got, b.Rows[r])
			}
			if k, ok := b.RowOf(start); !ok || k != r {
				t.Errorf("block %d row %d: RowOf(start=%d) = %d,%v", b.Key, r, start, k, ok)
			}
			if k, ok := b.RowOf(end - 1); !ok || k != r {
				t.Errorf("block %d row %d: RowOf(end-1=%d) = %d,%v", b.Key, r, end-1, k, ok)
			}
			if _, ok := snap.BaseHome(path, start); !ok {
				t.Errorf("block %d row %d: BaseHome(%s, %d) = false", b.Key, r, path, start)
			}
		}
	}
	return rows
}

// Open question (c), a run removed since the load (painted by the tint,
// paintedBlocks): its rows are found from the run's base line, which the
// tint's diff (bytetext) counts with a lone '\r' as a line end, while
// baseRows counts '\n' only. In a file with one lone '\r' above the run,
// every row of it can be commented on, quotes its own bytes, and jumps to
// base, and the block is the run's bytes (not the next line's). The
// files without a lone '\r' are the controls; the two lone-CR cases fail
// on editor 67573d386 too (LF included).
func TestZZCRLF2PaintedRunRowsQuoteAndHome(t *testing.T) {
	for _, tc := range []struct{ name, eol, head string }{
		{"crlf", "\r\n", "top\r\n"},
		{"lf", "\n", "top\n"},
		{"crlf_bom", "\r\n", "\xef\xbb\xbftop\r\n"},
		{"mixed_lf_run_in_crlf", "\n", "top\r\n"},
		{"crlf_lone_cr_above", "\r\n", "top\rhalf\r\n"},
		{"lf_lone_cr_above", "\n", "top\rhalf\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctxEOL := "\r\n"
			if strings.HasPrefix(tc.name, "lf") {
				ctxEOL = "\n"
			}
			var gone strings.Builder
			for i := 1; i <= 12; i++ {
				fmt.Fprintf(&gone, "gone %03d%s", i, tc.eol)
			}
			old := tc.head + "a" + ctxEOL + gone.String() + "z" + ctxEOL + "q" + ctxEOL
			now := tc.head + "a" + ctxEOL + gone.String() + "z" + ctxEOL + "Q" + ctxEOL
			doc, vd, bufs := buildReviewDocSplit(t, "f.txt", old, now, false)
			src := New(bufs)
			t.Cleanup(src.Close)
			src.Update(doc, tintOpts(tintTheme()))
			bs := vd.Buf.Snapshot()
			i := strings.Index(bs.Text().String(), "gone 001")
			ch, err := change.New(bs.Text().Len(), change.Replace{Start: i, End: i + gone.Len()})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
				t.Fatal(err)
			}
			snap := src.Current()
			var id view.ItemID
			for i := 0; i < snap.Len(); i++ {
				if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == vd {
					id = it.ID
				}
			}
			if id == 0 {
				t.Fatal("premise: no live item")
			}
			w, ok := windowOf(t, snap, vd)
			painted := false
			for _, b := range w.Blocks {
				painted = painted || (ok && len(b.Lines) > 0 && b.Lines[0] == "gone 001")
			}
			if !painted {
				t.Fatalf("premise: the removed run is not painted: %+v", w.Blocks)
			}
			blks := snap.BaseBlocks(id, vd.Buf.Snapshot())
			var run []BaseBlock
			for _, b := range blks {
				if len(b.Rows) > 0 && b.Rows[0] == "gone 001" {
					run = append(run, b)
				}
			}
			if len(run) != 1 {
				t.Fatalf("painted run: %d base blocks of it, want 1", len(run))
			}
			if s := string(run[0].Text[run[0].Start:run[0].End]); s != gone.String() {
				t.Errorf("painted run's base block is bytes %q, want %q", s, gone.String())
			}
			crlf2CheckRows(t, snap, "f.txt", run)
		})
	}
}
