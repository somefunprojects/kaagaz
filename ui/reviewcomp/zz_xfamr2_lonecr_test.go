package reviewcomp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamR2UnchangedEmptyCRLFAfterLoneCRFalsePaint: lfOnly keeps "\r\n"
// literally when it immediately follows a lone CR, while stripping "\r\n" to
// "\n" everywhere else. Whenever the same untouched empty CRLF line ("\r\n")
// follows a lone CR on only one side of the diff (e.g. a pure insertion or
// pure deletion above it, or editing the lone-CR line above it), diffFile
// compares "\r\n" against "\n" and falsely paints the untouched empty CRLF
// line as removed and added.
func TestZZXfamR2UnchangedEmptyCRLFAfterLoneCRFalsePaint(t *testing.T) {
	t.Run("pure_insert_before_empty_crlf_live", func(t *testing.T) {
		// Base: line 1 "a\r", line 2 "\r\n", line 3 "b\n"
		// Now:  line 1 "a\r", line 2 "x\n",  line 3 "\r\n", line 4 "b\n"
		// Only "x\n" was inserted; "\r\n" is byte-for-byte unchanged.
		oldSrc := "a\r\r\nb\n"
		newSrc := "a\rx\n\r\nb\n"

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
		if len(items) != 1 || items[0].Text.Doc != dLive {
			t.Fatalf("premise: expected 1 live item for f.txt, got %d", len(items))
		}
		bs := dLive.Buf.Snapshot()
		win, ok := items[0].Text.Window(bs)
		if !ok {
			t.Fatal("premise: window unavailable")
		}
		if len(win.Blocks) != 0 {
			t.Errorf("pure insertion painted phantom removed blocks %+v, want none", win.Blocks)
		}
		var added [][2]int
		for _, sp := range items[0].Text.Decor(bs, 0, bs.Text().Len()) {
			if !sp.Blanks {
				added = append(added, [2]int{sp.From, sp.To})
			}
		}
		wantAdded := [][2]int{{2, 4}} // "x\n" only
		if !slices.Equal(added, wantAdded) {
			t.Errorf("added decor spans = %v, want %v (untouched \"\\r\\n\" at [4,6) falsely painted added)", added, wantAdded)
		}
	})

	t.Run("pure_delete_before_empty_crlf_live", func(t *testing.T) {
		// Base: line 1 "a\r", line 2 "x\n", line 3 "\r\n", line 4 "b\n"
		// Now:  line 1 "a\r", line 2 "\r\n", line 3 "b\n"
		// Only "x\n" was deleted; nothing was added and "\r\n" is unchanged.
		oldSrc := "a\rx\n\r\nb\n"
		newSrc := "a\r\r\nb\n"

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
		if len(items) != 1 || items[0].Text.Doc != dLive {
			t.Fatalf("premise: expected 1 live item for f.txt, got %d", len(items))
		}
		bs := dLive.Buf.Snapshot()
		win, ok := items[0].Text.Window(bs)
		if !ok {
			t.Fatal("premise: window unavailable")
		}
		if len(win.Blocks) != 1 || !slices.Equal(win.Blocks[0].Lines, []string{"x"}) {
			t.Errorf("removed blocks = %+v, want single row [\"x\"] (untouched \"\\r\\n\" falsely painted removed)", win.Blocks)
		}
		var added [][2]int
		for _, sp := range items[0].Text.Decor(bs, 0, bs.Text().Len()) {
			if !sp.Blanks {
				added = append(added, [2]int{sp.From, sp.To})
			}
		}
		if len(added) != 0 {
			t.Errorf("pure deletion painted added decor spans %v, want none (untouched \"\\r\\n\" painted added)", added)
		}
		// Byte 4 is the start of untouched "\r\n" in oldSrc; it must not have a removed BaseHome.
		if _, ok := snap.BaseHome("f.txt", 4); ok {
			t.Errorf("BaseHome(f.txt, 4) = true for untouched \"\\r\\n\", want false")
		}
	})

	t.Run("edit_lone_cr_line_above_empty_crlf", func(t *testing.T) {
		// Base: line 1 "a\r",   line 2 "\r\n", line 3 "b\n"
		// Now:  line 1 "a\r\n", line 2 "\r\n", line 3 "b\n"
		// Only line 1 changed; line 2 ("\r\n") is byte-for-byte unchanged.
		rawBase := []byte("a\r\r\nb\n")
		rawNow := []byte("a\r\n\r\nb\n")

		var ft fileTint
		if !ft.setBase(rawBase) {
			t.Fatal("premise: setBase rejected valid UTF-8")
		}
		doc := view.NewDocument(string(rawNow), buffer.Options{})
		t.Cleanup(doc.Close)

		res := diffFile(context.Background(), ft.base, ft.baseBOM, ft.baseCRs, doc.Buf.Snapshot(), tintSyncCost)
		if res == nil {
			t.Fatal("premise: diffFile returned nil")
		}
		wantSpans := [][2]int{{0, 3}} // "a\r\n" only
		if !slices.Equal(res.spans, wantSpans) {
			t.Errorf("spans = %v, want %v (untouched line 2 \"\\r\\n\" at [3,5) painted added)", res.spans, wantSpans)
		}
		if len(res.blocks) != 1 || !slices.Equal(res.blocks[0].Lines, []string{"a"}) {
			t.Errorf("blocks = %+v, want single removed row [\"a\"]", res.blocks)
		}
	})

	t.Run("adjacent_r_rn_edit_leaves_second_crlf_untouched", func(t *testing.T) {
		// Base: "\r" + "\r\n" + "\r" + "\r\n" (4 lines)
		// Now:  "\r" + "\r\n" + "x\n" + "\r\n" (line 3 "\r" -> "x\n"; line 4 "\r\n" unchanged)
		rawBase := []byte("\r\r\n\r\r\n")
		rawNow := []byte("\r\r\nx\n\r\n")

		var ft fileTint
		if !ft.setBase(rawBase) {
			t.Fatal("premise: setBase rejected valid UTF-8")
		}
		doc := view.NewDocument(string(rawNow), buffer.Options{})
		t.Cleanup(doc.Close)

		res := diffFile(context.Background(), ft.base, ft.baseBOM, ft.baseCRs, doc.Buf.Snapshot(), tintSyncCost)
		if res == nil {
			t.Fatal("premise: diffFile returned nil")
		}
		wantSpans := [][2]int{{3, 5}} // "x\n" only
		if !slices.Equal(res.spans, wantSpans) {
			t.Errorf("spans = %v, want %v (untouched line 4 \"\\r\\n\" at [5,7) painted added)", res.spans, wantSpans)
		}
		if len(res.blocks) != 1 || !slices.Equal(res.blocks[0].Lines, []string{""}) {
			t.Errorf("blocks = %+v, want single removed row [\"\"] for line 3", res.blocks)
		}
	})

	t.Run("delete_200_lines_before_empty_crlf_falsely_cuts_block", func(t *testing.T) {
		// Exactly tintRemovedMax (200) removed lines between "a\r" and an untouched "\r\n".
		// The block must show all 200 rows uncut; instead diffFile absorbs the untouched
		// "\r\n" as a 201st removed row, cuts the block to 10 rows + a "191 more" note,
		// paints "\r\n" added, and makes OpenRemovedBase match untouched line 202.
		var oldB strings.Builder
		oldB.WriteString("a\r")
		for i := 1; i <= tintRemovedMax; i++ {
			fmt.Fprintf(&oldB, "l%03d\n", i)
		}
		oldB.WriteString("\r\ntail\n")
		oldSrc := oldB.String()
		newSrc := "a\r\r\ntail\n"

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
		if len(items) != 1 || items[0].Text.Doc != dLive {
			t.Fatalf("premise: expected 1 live item for f.txt, got %d", len(items))
		}
		bs := dLive.Buf.Snapshot()
		win, ok := items[0].Text.Window(bs)
		if !ok {
			t.Fatal("premise: window unavailable")
		}
		if len(win.Blocks) != 1 || len(win.Blocks[0].Lines) != tintRemovedMax {
			t.Errorf("200-line deletion before untouched \"\\r\\n\": got %d blocks (first %d lines), want 1 uncut block of %d lines",
				len(win.Blocks), len(win.Blocks[0].Lines), tintRemovedMax)
		}
		// Line 202 (1-based) is the untouched "\r\n", not a removed line.
		if src.OpenRemovedBase(items[0].ID, bs, tintRemovedMax+2, tintRemovedMax+2) {
			t.Errorf("OpenRemovedBase matched untouched line %d", tintRemovedMax+2)
		}
	})
}

// TestZZXfamR2CRLFFlipOnEmptyLineAfterLoneCRDropsBadgeAndPaintsLine: when line 1
// changes away from a lone CR ("a\r" -> "c\n") and line 2 ONLY converts its
// ending between CRLF and LF ("\r\n" <-> "\n"), lfOnly keeps "\r\n" on the
// lone-CR side and strips it to "\n" on the other. diffFile therefore paints
// the endings-only line 2 as removed and added AND drops the "line endings
// changed" header badge.
func TestZZXfamR2CRLFFlipOnEmptyLineAfterLoneCRDropsBadgeAndPaintsLine(t *testing.T) {
	// Control premise: without a lone CR on line 1, the exact same edit on line 1
	// plus CRLF->LF on line 2 paints only line 1 and shows "line endings changed".
	{
		dCtrl := view.NewDocument("c\n\nb\n", buffer.Options{})
		t.Cleanup(dCtrl.Close)
		docCtrl := buildReviewDocWithDeletes(t,
			map[string]string{"ctrl.txt": "a\n\r\nb\n"},
			map[string]string{"ctrl.txt": "c\n\nb\n"},
		)
		srcCtrl := New(&memBuffers{docs: map[string]*view.Document{"ctrl.txt": dCtrl}})
		t.Cleanup(srcCtrl.Close)
		opts := tintOpts(tintTheme())
		srcCtrl.Update(docCtrl, opts)
		settle(t, srcCtrl, docCtrl, opts)
		if got := badgeInHead(srcCtrl.Current(), "ctrl.txt"); got != "line endings changed" {
			t.Fatalf("premise: control head badge = %q, want %q", got, "line endings changed")
		}
	}

	cases := []struct {
		name      string
		oldSrc    string
		newSrc    string
		wantSpans [][2]int
		wantOld   []string
	}{
		{
			name:      "crlf_to_lf_after_edited_lone_cr",
			oldSrc:    "a\r\r\nb\n",
			newSrc:    "c\n\nb\n",
			wantSpans: [][2]int{{0, 2}}, // "c\n" only
			wantOld:   []string{"a"},
		},
		{
			name:      "lf_to_crlf_after_introduced_lone_cr",
			oldSrc:    "c\n\nb\n",
			newSrc:    "a\r\r\nb\n",
			wantSpans: [][2]int{{0, 2}}, // "a\r" only
			wantOld:   []string{"c"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ft fileTint
			if !ft.setBase([]byte(tc.oldSrc)) {
				t.Fatal("premise: setBase rejected valid UTF-8")
			}
			dLive := view.NewDocument(tc.newSrc, buffer.Options{})
			t.Cleanup(dLive.Close)

			res := diffFile(context.Background(), ft.base, ft.baseBOM, ft.baseCRs, dLive.Buf.Snapshot(), tintSyncCost)
			if res == nil {
				t.Fatal("premise: diffFile returned nil")
			}
			if !slices.Equal(res.spans, tc.wantSpans) {
				t.Errorf("spans = %v, want %v (endings-only line 2 falsely painted added)", res.spans, tc.wantSpans)
			}
			if len(res.blocks) != 1 || !slices.Equal(res.blocks[0].Lines, tc.wantOld) {
				t.Errorf("blocks = %+v, want single removed row %q", res.blocks, tc.wantOld)
			}
			if res.badge != "line endings changed" {
				t.Errorf("diffFile badge = %q, want %q", res.badge, "line endings changed")
			}

			doc := buildReviewDocWithDeletes(t, map[string]string{"f.txt": tc.oldSrc}, map[string]string{"f.txt": tc.newSrc})
			src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": dLive}})
			t.Cleanup(src.Close)
			opts := tintOpts(tintTheme())
			src.Update(doc, opts)
			settle(t, src, doc, opts)
			if got := badgeInHead(src.Current(), "f.txt"); got != "line endings changed" {
				t.Errorf("file head badge = %q, want %q", got, "line endings changed")
			}
		})
	}
}
