package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (false red; LF subcases are regressions vs editor 67573d386):
// fileTint.setBase normalizes CRLF with lfOnly, which turns "\r\r\n" (a lone
// CR immediately followed by CRLF: 2 bytetext lines) into "\r\n" (1 bytetext
// line). diffFile's h.Base.Start is therefore 1 line smaller than
// bytetext.New(rawBase) in baseText/baseRows AND 1 line smaller than
// pt.BaseLine from changeset. As a result:
//   - Load-time live hunks fail to match own[k].BaseLine in tintRemoved and
//     fall through to paintedBlocks -> baseRows, landing 1 line too early.
//   - Runs removed after load also land 1 line too early.
//   - RowRange returns ok=false (comment refused), BaseHome returns false
//     (and disagrees before vs after EnsureDoc on past-cap copies), and
//     keepWhole passes the wrong byte span to KeepRemoved.
func TestZZCRLF3DoubleCRBeforeLFShiftsBaseRows(t *testing.T) {
	t.Run("load_time_live_hunk", func(t *testing.T) {
		for _, tc := range []struct{ name, eol, head string }{
			{"lf_below_cr_crlf", "\n", "top\r\r\n"},
			{"crlf_below_cr_crlf", "\r\n", "top\r\r\n"},
			{"bom_lf_below_cr_crlf", "\n", "\xef\xbb\xbf\r\r\n"},
			{"bom_crlf_below_cr_crlf", "\r\n", "\xef\xbb\xbf\r\r\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				oldText := tc.head + "keep" + tc.eol + "old1" + tc.eol + "tail" + tc.eol
				newText := tc.head + "keep" + tc.eol + "new1" + tc.eol + "tail" + tc.eol
				doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldText, newText, false)
				if strings.HasPrefix(newText, string(bom)) {
					d, err := view.NewDocumentBytes([]byte(newText), buffer.Options{})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(d.Close)
					vd = d
					bufs = &memBuffers{docs: map[string]*view.Document{"f.txt": vd}}
				}
				src := New(bufs)
				t.Cleanup(src.Close)
				snap := src.Update(doc, tintOpts(tintTheme()))

				items := findFileTextItems(snap, "f.txt")
				if len(items) != 1 || items[0].Text.Doc != vd {
					t.Fatalf("premise: expected 1 live item, got %d", len(items))
				}
				blks := snap.BaseBlocks(items[0].ID, vd.Buf.Snapshot())
				if len(blks) != 1 {
					t.Fatalf("premise: expected 1 base block, got %d", len(blks))
				}
				wantStart := strings.Index(oldText, "old1")
				wantQuote := "old1" + tc.eol
				if got := string(blks[0].Text[blks[0].Start:blks[0].End]); got != wantQuote {
					t.Errorf("base block covers %q (bytes %d..%d), want %q (bytes %d..%d)",
						got, blks[0].Start, blks[0].End, wantQuote, wantStart, wantStart+len(wantQuote))
				}
				start, end, _, _, ok := blks[0].RowRange(0, 0)
				if !ok {
					t.Errorf("RowRange(0, 0) refused (comment on removed row refused)")
				} else if got := string(blks[0].Text[start:end]); got != wantQuote {
					t.Errorf("RowRange quotes %q, want %q", got, wantQuote)
				}
				if _, ok := snap.BaseHome("f.txt", wantStart); !ok {
					t.Errorf("BaseHome(f.txt, %d) = false, want true", wantStart)
				}
			})
		}
	})

	t.Run("removed_since_load", func(t *testing.T) {
		for _, tc := range []struct{ name, eol string }{
			{"lf", "\n"},
			{"crlf", "\r\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				oldText := "top\r\r\na" + tc.eol + "gone1" + tc.eol + "gone2" + tc.eol + "z" + tc.eol + "q" + tc.eol
				newText := "top\r\r\na" + tc.eol + "gone1" + tc.eol + "gone2" + tc.eol + "z" + tc.eol + "Q" + tc.eol
				doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldText, newText, false)
				src := New(bufs)
				t.Cleanup(src.Close)
				src.Update(doc, tintOpts(tintTheme()))

				bs := vd.Buf.Snapshot()
				i := strings.Index(bs.Text().String(), "gone1")
				gone := "gone1" + tc.eol + "gone2" + tc.eol
				ch, err := change.New(bs.Text().Len(), change.Replace{Start: i, End: i + len(gone)})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
					t.Fatal(err)
				}
				snap := src.Current()
				items := findFileTextItems(snap, "f.txt")
				if len(items) != 1 {
					t.Fatalf("premise: expected 1 live item, got %d", len(items))
				}
				blks := snap.BaseBlocks(items[0].ID, vd.Buf.Snapshot())
				var found *BaseBlock
				for k := range blks {
					if len(blks[k].Rows) > 0 && blks[k].Rows[0] == "gone1" {
						found = &blks[k]
						break
					}
				}
				if found == nil {
					t.Fatalf("premise: no base block for newly-removed run (got %+v)", blks)
				}
				if got := string(found.Text[found.Start:found.End]); got != gone {
					t.Errorf("base block covers %q, want %q", got, gone)
				}
				if _, _, _, _, ok := found.RowRange(0, 0); !ok {
					t.Errorf("RowRange(0, 0) refused on newly-removed run below \\r\\r\\n")
				}
				off := strings.Index(oldText, "gone1")
				if _, ok := snap.BaseHome("f.txt", off); !ok {
					t.Errorf("BaseHome(f.txt, %d) = false, want true", off)
				}
			})
		}
	})

	t.Run("past_cap_basehome_across_ensure_doc", func(t *testing.T) {
		oldFiles := map[string]string{
			"a_cap.go":  "package p\n\nfunc Cap() int { return 1 }\n",
			"z_mod.txt": "top\r\r\nkeep\nold1\ntail\n",
		}
		newFiles := map[string]string{
			"a_cap.go":  "package p\n\nfunc Cap() int { return 2 } //nolint\n",
			"z_mod.txt": "top\r\r\nkeep\nnew1\ntail\n",
		}
		dCap := view.NewDocument(newFiles["a_cap.go"], buffer.Options{})
		t.Cleanup(dCap.Close)
		dMod := view.NewDocument(newFiles["z_mod.txt"], buffer.Options{})
		t.Cleanup(dMod.Close)
		doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_mod.txt": dMod}})
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{MaxFiles: 1})

		items := findFileTextItems(snap, "z_mod.txt")
		if len(items) != 1 || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
			t.Fatalf("premise: expected 1 deferred past-cap copy for z_mod.txt, got %d", len(items))
		}
		off := strings.Index(oldFiles["z_mod.txt"], "old1")
		idBefore, before := snap.BaseHome("z_mod.txt", off)
		if items[0].Text.EnsureDoc() == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
		idAfter, after := snap.BaseHome("z_mod.txt", off)
		if !before || !after || idBefore != idAfter {
			t.Errorf("BaseHome(z_mod.txt, old1) disagreed across EnsureDoc: before=(%v,%v), after=(%v,%v); want both (id, true)",
				idBefore, before, idAfter, after)
		}
	})

	t.Run("keepWhole_tall_run_below_cr_crlf", func(t *testing.T) {
		var rem strings.Builder
		for i := 1; i <= tintRemovedMax+5; i++ {
			fmt.Fprintf(&rem, "rem %03d\r\n", i)
		}
		oldText := "top\r\r\nkeep\r\n" + rem.String() + "tail\r\n"
		newText := "top\r\r\nkeep\r\nreplaced\r\ntail\r\n"
		off205 := strings.Index(oldText, "rem 205")
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldText, newText, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		src.KeepRemoved = func(path string, start, end int) bool {
			return path == "f.txt" && off205 >= start && off205 < end
		}
		snap := src.Update(doc, tintOpts(tintTheme()))
		items := findFileTextItems(snap, "f.txt")
		if len(items) != 1 {
			t.Fatalf("premise: expected 1 live item, got %d", len(items))
		}
		win, ok := items[0].Text.Window(vd.Buf.Snapshot())
		if !ok || len(win.Blocks) == 0 {
			t.Fatal("premise: no window blocks")
		}
		if len(win.Blocks[0].Lines) != tintRemovedMax+5 {
			t.Errorf("205-line removed run below \\r\\r\\n with comment on line 205 was cut to %d lines, want %d",
				len(win.Blocks[0].Lines), tintRemovedMax+5)
		}
	})
}

// BIG (false red + EnsureDoc/keepWhole disagreement; open question (a)):
// When a removed run itself contains "\r\r\n" (e.g. a deleted file or a
// newly-removed run), lfOnly turns "foo\r\r\n" into "foo\r\n", cutLines strips
// the synthetic CRLF '\r' to emit "foo", and baseRowEnd (which ca87fdb26
// changed to accept lone '\r' anywhere) stops after the first '\r' ("foo\r"),
// leaving "\r\n" unconsumed before row 1. RowRange(1, 1) then refuses comments
// on row 1 and every row after it, and BaseHome on a 205-line deleted CRLF file
// disagrees before vs after EnsureDoc.
func TestZZCRLF3DoubleCRBeforeLFInsideRemovedRun(t *testing.T) {
	t.Run("deleted_file_rows_and_quotes", func(t *testing.T) {
		oldText := "foo\r\r\nbar\r\nbaz\r\n"
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"gone.txt": oldText},
			map[string]string{"gone.txt": "\x00gone"},
		)
		src := New(&memBuffers{docs: map[string]*view.Document{}})
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{MaxFiles: 64})
		items := findFileTextItems(snap, "gone.txt")
		if len(items) != 1 || items[0].Text.EnsureDoc == nil {
			t.Fatalf("premise: expected 1 deferred deleted copy, got %d", len(items))
		}
		d := items[0].Text.EnsureDoc()
		if d == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
		blks := snap.BaseBlocks(items[0].ID, d.Buf.Snapshot())
		if len(blks) != 1 {
			t.Fatalf("premise: expected 1 base block, got %d", len(blks))
		}
		if got := string(blks[0].Text[blks[0].Start:blks[0].End]); got != oldText {
			t.Errorf("base block covers %q, want whole deleted file %q", got, oldText)
		}
		for r := range blks[0].Rows {
			if _, _, _, _, ok := blks[0].RowRange(r, r); !ok {
				t.Errorf("RowRange(%d, %d) on row %q returned false (comment refused)", r, r, blks[0].Rows[r])
			}
		}
		offBaz := strings.Index(oldText, "baz")
		if _, ok := snap.BaseHome("gone.txt", offBaz); !ok {
			t.Errorf("BaseHome(gone.txt, baz at %d) = false after EnsureDoc, want true", offBaz)
		}
	})

	t.Run("deleted_205_lines_cut_disagrees_across_ensure_doc", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("l001\r\r\n")
		for ln := 2; ln <= tintRemovedMax+5; ln++ {
			fmt.Fprintf(&b, "l%03d\r\n", ln)
		}
		oldText := b.String()
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"gone205.txt": oldText},
			map[string]string{"gone205.txt": "\x00gone"},
		)
		src := New(&memBuffers{docs: map[string]*view.Document{}})
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{MaxFiles: 64})
		items := findFileTextItems(snap, "gone205.txt")
		if len(items) != 1 || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
			t.Fatalf("premise: expected 1 deferred deleted copy, got %d", len(items))
		}
		// the 10th row, the cut's last shown: "l001\r\r\n" is two of the
		// diff's lines (a lone CR, then CR LF), so it is l009's (edited
		// 2026-12-07, R81N bare CR: was l010, the 10th row while a lone CR
		// before CR LF stayed in its row)
		off10 := strings.Index(oldText, "l009")
		idBefore, before := snap.BaseHome("gone205.txt", off10)
		if items[0].Text.EnsureDoc() == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
		idAfter, after := snap.BaseHome("gone205.txt", off10)
		if !before || !after || idBefore != idAfter {
			t.Errorf("BaseHome(gone205.txt, line 10) disagreed across EnsureDoc: before=(%v,%v), after=(%v,%v); want both (id, true)",
				idBefore, before, idAfter, after)
		}
	})
}
