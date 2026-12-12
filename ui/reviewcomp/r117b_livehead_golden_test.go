package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func liveGoldenDoc(t *testing.T, data []byte) *view.Document {
	t.Helper()
	d, err := view.NewDocumentBytes(data, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func liveGoldenEdit(t *testing.T, d *view.Document, from, to string) {
	t.Helper()
	s0 := d.Buf.Snapshot()
	idx := strings.Index(s0.Text().String(), from)
	if idx < 0 {
		t.Fatalf("premise: %q not in buffer", from)
	}
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: idx, End: idx + len(from), Text: to})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !d.Modified() {
		t.Fatal("premise: document not modified after edit")
	}
}

func liveGoldenSettle(t *testing.T, s *Source, doc *reviewdoc.Doc, opts Options) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if names := s.SettleTints(); len(names) > 0 {
			s.Patch(doc, opts, Change{Tail: -1, Names: names})
		}
		if !s.TintsBusy() {
			if names := s.SettleTints(); len(names) > 0 {
				s.Patch(doc, opts, Change{Tail: -1, Names: names})
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("liveGoldenSettle: timed out waiting for tints")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// liveGoldenHeadBadges returns the badge (or "") for every HeadFile row of path
// in snap, in display order.
func liveGoldenHeadBadges(snap *Snapshot, path string) []string {
	var out []string
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadFile {
			continue
		}
		ri := snap.ItemOf(it.ID)
		if ri == nil || (ri.NewPath != path && ri.OldPath != path) {
			continue
		}
		badge := ""
		for _, c := range it.Head.Cells {
			switch c.Text {
			case "line endings changed", "byte order mark changed", "line endings and byte order mark changed":
				badge = c.Text
			}
		}
		out = append(out, badge)
	}
	return out
}

func formatHeadBadges(bs []string) string {
	quoted := make([]string, len(bs))
	for i, b := range bs {
		quoted[i] = fmt.Sprintf("%q", b)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// TestR117BLiveHeadBadgesGolden proves that live file heads produce byte-for-byte
// identical badges to editor e43fb6bfb across the badge corpus (BOM, CRLF,
// mixed endings, binary, non-UTF-8, folded, unsaved, multi-run, and reload
// cases). To regenerate on editor e43fb6bfb, run with UPDATE_LIVEHEAD_GOLDEN=1.
func TestR117BLiveHeadBadgesGolden(t *testing.T) {
	const B = "\xef\xbb\xbf"
	const capOld = "package cap\n\nfunc Cap() int { return 1 }\n"
	const capNew = "package cap\n\nfunc Cap() int { return 2 } //nolint\n"

	var lines []string
	record := func(name string, badges []string) {
		if len(badges) == 0 {
			t.Fatalf("case %s produced 0 HeadFile rows", name)
		}
		lines = append(lines, fmt.Sprintf("%s: %s", name, formatHeadBadges(badges)))
	}

	// 1. Single-file live corpus: existing tint/badge cases plus BOM, CRLF,
	//    mixed endings, added/deleted/empty, binary, and non-UTF-8 cases.
	type singleCase struct {
		name   string
		hasOld bool
		oldS   string
		hasNew bool
		newS   string
		bufS   string // defaults to newS when empty and hasNew
		useBuf bool   // true if bufS overrides newS (e.g. unsaved edits)
		nilOld bool   // clear fc.Old.Data to test empty base (Size=0, Data=nil)
	}
	singles := []singleCase{
		// Existing tint_test.go / zz_r117a_diff_test.go / r117b_copies_test.go cases
		{name: "crlf_to_lf", hasOld: true, oldS: "a\r\nb\r\nc\r\n", hasNew: true, newS: "a\nb\nc\n"},
		{name: "lf_to_crlf", hasOld: true, oldS: "a\nb\nc\n", hasNew: true, newS: "a\r\nb\r\nc\r\n"},
		{name: "one_line_ending_lf_to_crlf", hasOld: true, oldS: "a\nb\nc\n", hasNew: true, newS: "a\nb\r\nc\n"},
		{name: "bom_removed", hasOld: true, oldS: B + "a\nb\nc\n", hasNew: true, newS: "a\nb\nc\n"},
		{name: "bom_added", hasOld: true, oldS: "a\nb\nc\n", hasNew: true, newS: B + "a\nb\nc\n"},
		{name: "crlf_and_bom_removed", hasOld: true, oldS: B + "a\r\nb\r\nc\r\n", hasNew: true, newS: "a\nb\nc\n"},
		{name: "bom_preserved_with_edit", hasOld: true, oldS: B + "a\nb\nc\n", hasNew: true, newS: B + "a\nB\nc\n"},
		{name: "ordinary_lf_edit", hasOld: true, oldS: "a\nb\nc\n", hasNew: true, newS: "a\nB\nc\n"},
		{name: "added_file_plain", hasOld: false, hasNew: true, newS: "hello\nworld\n"},
		{name: "added_file_with_bom", hasOld: false, hasNew: true, newS: B + "hello\nworld\n"},
		{name: "added_file_crlf", hasOld: false, hasNew: true, newS: "hello\r\nworld\r\n"},
		{name: "empty_base_nil_data_bom_added", hasOld: true, oldS: "", hasNew: true, newS: B + "hello\n", nilOld: true},
		{name: "emptied_file_had_bom", hasOld: true, oldS: B + "a\nb\n", hasNew: true, newS: ""},
		// Mixed-ending and partial-CRLF cases
		{name: "partial_crlf_mixed_to_crlf", hasOld: true, oldS: "a\r\nb\nc\n", hasNew: true, newS: "a\r\nb\r\nc\r\n"},
		{name: "partial_crlf_flip_with_edit", hasOld: true, oldS: "a\r\nb\r\nc\r\nd\r\n", hasNew: true, newS: "a\nb\nC\nd\n"},
		{name: "pure_to_mixed_added_crlf_line", hasOld: true, oldS: "a\nb\n", hasNew: true, newS: "a\nb\nc\r\n"},
		{name: "pure_to_mixed_edited_crlf_line", hasOld: true, oldS: "a\nb\nc\n", hasNew: true, newS: "a\nB\r\nc\n"},
		{name: "mixed_to_pure_deleted_crlf_line", hasOld: true, oldS: "a\nb\r\nc\n", hasNew: true, newS: "a\nc\n"},
		{name: "no_final_nl_added_crlf", hasOld: true, oldS: "a\nb", hasNew: true, newS: "a\nb\r\n"},
		{name: "lone_cr_to_crlf", hasOld: true, oldS: "a\rb\n", hasNew: true, newS: "a\r\nb\n"},
		// Binary and non-UTF-8 cases
		{name: "binary_base_with_bom_to_text", hasOld: true, oldS: B + "\x01\x02\x03\x04\x05\x06a\n", hasNew: true, newS: "a\n"},
		{name: "text_to_binary_with_bom", hasOld: true, oldS: "a\n", hasNew: true, newS: B + "\x01\x02\x03\x04\x05\x06a\n"},
		{name: "binary_base_nul_with_bom_to_text", hasOld: true, oldS: B + "hello\x00world\n", hasNew: true, newS: "hello\n"},
		{name: "invalid_utf8_in_old_hunk_bom", hasOld: true, oldS: B + "hello\xff\n", hasNew: true, newS: "hello\n"},
		{name: "invalid_utf8_in_old_unchanged_line_bom", hasOld: true, oldS: B + "line1\n\xff\n", hasNew: true, newS: "line1\nfixed\n"},
		{name: "invalid_utf8_in_new_side_bom", hasOld: true, oldS: "line1\n", hasNew: true, newS: B + "line1\n\xff\n"},
		{name: "invalid_utf8_both_unchanged_bom_only", hasOld: true, oldS: B + "line1\n\xff\n", hasNew: true, newS: "line1\n\xff\n"},
		// Unsaved live buffer overrides
		{name: "unsaved_buf_restores_crlf", hasOld: true, oldS: "a\r\nb\r\nc\r\n", hasNew: true, newS: "a\nb\nc\n", bufS: "a\r\nb\r\nc\r\n", useBuf: true},
		{name: "unsaved_buf_adds_bom_not_on_disk", hasOld: true, oldS: "a\nb\n", hasNew: true, newS: "a\nb\nc\n", bufS: B + "a\nb\nc\n", useBuf: true},
	}

	for _, tc := range singles {
		oldM, newM := map[string]string{}, map[string]string{}
		if tc.hasOld {
			oldM["f.txt"] = tc.oldS
		}
		if tc.hasNew {
			newM["f.txt"] = tc.newS
		}
		doc := buildReviewDocWithDeletes(t, oldM, newM)
		if tc.nilOld {
			for _, it := range doc.Items {
				if fc := it.FileChange(); fc != nil {
					fc.Old.Data = nil
				}
			}
		}
		docs := map[string]*view.Document{}
		if tc.hasNew {
			b := tc.newS
			if tc.useBuf {
				b = tc.bufS
			}
			docs["f.txt"] = liveGoldenDoc(t, []byte(b))
		}
		src := New(&memBuffers{docs: docs})
		opts := tintOpts(tintTheme())
		src.Update(doc, opts)
		liveGoldenSettle(t, src, doc, opts)
		record(tc.name, liveGoldenHeadBadges(src.Current(), "f.txt"))
		src.Close()
	}

	// 2. Folded live file cases
	{
		docCRLF := buildReviewDocWithDeletes(t, map[string]string{"f.txt": "a\r\nb\r\nc\r\n"}, map[string]string{"f.txt": "a\nb\nc\n"})
		dCRLF := liveGoldenDoc(t, []byte("a\nb\nc\n"))
		src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": dCRLF}})
		opts := tintOpts(tintTheme())
		opts.FoldFiles = map[string]bool{"f.txt": true}
		src.Update(docCRLF, opts)
		liveGoldenSettle(t, src, docCRLF, opts)
		record("folded_live_initial_crlf", liveGoldenHeadBadges(src.Current(), "f.txt"))
		src.Close()
	}
	{
		docBOM := buildReviewDocWithDeletes(t, map[string]string{"f.txt": B + "a\nb\nc\n"}, map[string]string{"f.txt": "a\nb\nc\n"})
		dBOM := liveGoldenDoc(t, []byte("a\nb\nc\n"))
		src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": dBOM}})
		opts := tintOpts(tintTheme())
		opts.FoldFiles = map[string]bool{"f.txt": true}
		src.Update(docBOM, opts)
		liveGoldenSettle(t, src, docBOM, opts)
		record("folded_live_initial_bom", liveGoldenHeadBadges(src.Current(), "f.txt"))
		src.Close()
	}
	{
		docCRLF := buildReviewDocWithDeletes(t, map[string]string{"f.txt": "a\r\nb\r\nc\r\n"}, map[string]string{"f.txt": "a\nb\nc\n"})
		dCRLF := liveGoldenDoc(t, []byte("a\nb\nc\n"))
		src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": dCRLF}})
		opts := tintOpts(tintTheme())
		src.Update(docCRLF, opts)
		liveGoldenSettle(t, src, docCRLF, opts)
		foldOpts := opts
		foldOpts.FoldFiles = map[string]bool{"f.txt": true}
		if !src.FoldFile(foldOpts, "f.txt") {
			t.Fatalf("folded_live_after_settle_via_foldfile: FoldFile refused (%q)", src.Refusal())
		}
		record("folded_live_after_settle_via_foldfile", liveGoldenHeadBadges(src.Current(), "f.txt"))
		src.Close()
	}
	{
		o1 := "a\r\nb\r\nc\r\n"
		n1 := "a\nb_v1\nc\n"
		n2 := "a\nb_v2\nc\n"
		doc1 := buildReviewDocWithDeletes(t, map[string]string{"f.txt": o1}, map[string]string{"f.txt": n1})
		doc2 := buildReviewDocWithDeletes(t, map[string]string{"f.txt": o1}, map[string]string{"f.txt": n2})
		dLive := liveGoldenDoc(t, []byte(n1))
		src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": dLive}})
		opts := tintOpts(tintTheme())
		opts.Base = &BaseText{
			Key:  "pinned-base-sha",
			Read: func(context.Context, string, int64) ([]byte, error) { return []byte(o1), nil },
		}
		src.Update(doc1, opts)
		liveGoldenSettle(t, src, doc1, opts)
		liveGoldenEdit(t, dLive, "b_v1", "b_v2")
		src.Update(doc2, opts)
		liveGoldenSettle(t, src, doc2, opts)
		foldOpts := opts
		foldOpts.FoldFiles = map[string]bool{"f.txt": true}
		if !src.FoldFile(foldOpts, "f.txt") {
			t.Fatalf("folded_live_same_base_reload_then_foldfile: FoldFile refused (%q)", src.Refusal())
		}
		record("folded_live_same_base_reload_then_foldfile", liveGoldenHeadBadges(src.Current(), "f.txt"))
		src.Close()
	}

	// 3. Unsaved live file with look-alike first item past MaxFiles=1 & position-0 mark Patch
	{
		oldSrc := "package z\n\nfunc One() int {\n\t// old\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
		diskSrc := B + "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 2\n}\n"
		bufSrc := "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 2\n}\n"
		cOld := "package cap\n\nfunc Cap() int {\n\treturn 1\n}\n"
		cNew := "package cap\n\nfunc Cap(x int) int {\n\treturn x //nolint\n}\n"
		dCap := view.NewDocument(cNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		dLive := liveGoldenDoc(t, []byte(bufSrc))
		liveGoldenEdit(t, dLive, "return 2\n}\n", "return 99\n}\n")
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.go": cOld, "z_file.go": oldSrc},
			map[string]string{"a_cap.go": cNew, "z_file.go": diskSrc},
		)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_file.go": dLive}})
		past := tintOpts(tintTheme())
		past.MaxFiles = 1
		src.Update(doc, past)
		liveGoldenSettle(t, src, doc, past)
		record("unsaved_live_lookalike_item0_past_cap_position", liveGoldenHeadBadges(src.Current(), "z_file.go"))
		src.Close()
	}
	{
		oldSrc := "package z\n\nfunc One() int {\n\t// old\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
		diskSrc := B + "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 2\n}\n"
		bufSrc := "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 2\n}\n"
		dCap := view.NewDocument(capNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		dLive := liveGoldenDoc(t, []byte(bufSrc))
		liveGoldenEdit(t, dLive, "return 2\n}\n", "return 99\n}\n")
		doc := buildReviewDocWithDeletes(t,
			map[string]string{
				"a_unsaved.go": oldSrc,
				"b_cap.go":     capOld,
				"c_past.go":    "package c\n\nfunc c() int { return 1 }\n",
			},
			map[string]string{
				"a_unsaved.go": diskSrc,
				"b_cap.go":     capNew,
				"c_past.go":    "package c\n\nfunc c() int { return 2 }\n",
			},
		)
		sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), doc.Ledger, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		doc0 := sess.Doc()
		var firstA reviewdoc.ContentID
		for _, it := range doc0.Items {
			if it.NewPath == "a_unsaved.go" {
				firstA = it.Content
				break
			}
		}
		if err := sess.Mark(firstA); err != nil {
			t.Fatal(err)
		}
		doc1 := sess.Doc()
		rows, tail, _ := doc1.Since(doc0.Gen())
		src := New(&memBuffers{docs: map[string]*view.Document{"a_unsaved.go": dLive, "b_cap.go": dCap}})
		past := tintOpts(tintTheme())
		past.MaxFiles = 1
		src.Update(doc0, past)
		liveGoldenSettle(t, src, doc0, past)
		if !src.Patch(doc1, past, Change{Rows: rows, Tail: tail}) {
			t.Fatalf("unsaved_live_position0_after_mark_patch: Patch refused (%q)", src.Refusal())
		}
		liveGoldenSettle(t, src, doc1, past)
		record("unsaved_live_position0_after_mark_patch", liveGoldenHeadBadges(src.Current(), "a_unsaved.go"))
		src.Close()
	}

	// 4. Multi-run live files (split across Decisions and Routine lanes)
	{
		bOld := "package b\r\n\nfunc One() int {\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
		bNew := "package b\n\nfunc One() int {\n\treturn 2 //nolint\n}\n\nfunc two() int {\n\treturn 2\n}\n"
		mOld := "package m\n\nfunc M() int {\n\treturn 1\n}\n"
		mNew := "package m\n\nfunc M() int {\n\treturn 2 //nolint\n}\n"
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"b_file.go": bOld, "m_mid.go": mOld},
			map[string]string{"b_file.go": bNew, "m_mid.go": mNew},
		)
		dB := liveGoldenDoc(t, []byte(bNew))
		dM := liveGoldenDoc(t, []byte(mNew))
		src := New(&memBuffers{docs: map[string]*view.Document{"b_file.go": dB, "m_mid.go": dM}})
		opts := tintOpts(tintTheme())
		src.Update(doc, opts)
		liveGoldenSettle(t, src, doc, opts)
		record("multi_run_split_across_lanes_crlf", liveGoldenHeadBadges(src.Current(), "b_file.go"))
		src.Close()
	}
	{
		bOld := "package b\n\nfunc One() int {\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
		bNew := B + "package b\n\nfunc One() int {\n\treturn 2 //nolint\n}\n\nfunc two() int {\n\treturn 2\n}\n"
		mOld := "package m\n\nfunc M() int {\n\treturn 1\n}\n"
		mNew := "package m\n\nfunc M() int {\n\treturn 2 //nolint\n}\n"
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"b_file.go": bOld, "m_mid.go": mOld},
			map[string]string{"b_file.go": bNew, "m_mid.go": mNew},
		)
		dB := liveGoldenDoc(t, []byte(bNew))
		dM := liveGoldenDoc(t, []byte(mNew))
		src := New(&memBuffers{docs: map[string]*view.Document{"b_file.go": dB, "m_mid.go": dM}})
		opts := tintOpts(tintTheme())
		src.Update(doc, opts)
		liveGoldenSettle(t, src, doc, opts)
		record("multi_run_split_across_lanes_bom", liveGoldenHeadBadges(src.Current(), "b_file.go"))
		src.Close()
	}

	// 5. Live reloads: same-base look-alike item 0, base moved clearing BOM, disk restoring CRLF
	{
		oldSrc := "package z\r\n\nfunc One() int {\n\t// old\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
		new1 := "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 10\n}\n"
		new2 := "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 20\n}\n"
		doc1 := buildReviewDocWithDeletes(t, map[string]string{"z_file.go": oldSrc}, map[string]string{"z_file.go": new1})
		doc2 := buildReviewDocWithDeletes(t, map[string]string{"z_file.go": oldSrc}, map[string]string{"z_file.go": new2})
		dLive := liveGoldenDoc(t, []byte(new1))
		src := New(&memBuffers{docs: map[string]*view.Document{"z_file.go": dLive}})
		opts := tintOpts(tintTheme())
		opts.Base = &BaseText{
			Key:  "pinned-base-sha",
			Read: func(context.Context, string, int64) ([]byte, error) { return []byte(oldSrc), nil },
		}
		src.Update(doc1, opts)
		liveGoldenSettle(t, src, doc1, opts)
		liveGoldenEdit(t, dLive, "return 10", "return 20")
		src.Update(doc2, opts)
		liveGoldenSettle(t, src, doc2, opts)
		record("two_item_live_lookalike_item0_same_base_reload", liveGoldenHeadBadges(src.Current(), "z_file.go"))
		src.Close()
	}
	{
		doc1 := buildReviewDocWithDeletes(t, map[string]string{"f.txt": "a\nb\nc\n"}, map[string]string{"f.txt": B + "a\nb\nc\nd\n"})
		doc2 := buildReviewDocWithDeletes(t, map[string]string{"f.txt": B + "a\nb\nc\n"}, map[string]string{"f.txt": B + "a\nb\nc\nd\n"})
		dLive := liveGoldenDoc(t, []byte(B+"a\nb\nc\nd\n"))
		src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": dLive}})
		opts := tintOpts(tintTheme())
		src.Update(doc1, opts)
		liveGoldenSettle(t, src, doc1, opts)
		src.Update(doc2, opts)
		liveGoldenSettle(t, src, doc2, opts)
		record("live_reload_base_moved_clears_bom", liveGoldenHeadBadges(src.Current(), "f.txt"))
		src.Close()
	}
	{
		doc1 := buildReviewDocWithDeletes(t, map[string]string{"f.txt": "a\r\nb\r\nc\r\n"}, map[string]string{"f.txt": "a\nb\nc\nd\n"})
		doc2 := buildReviewDocWithDeletes(t, map[string]string{"f.txt": "a\r\nb\r\nc\r\n"}, map[string]string{"f.txt": "a\r\nb\r\nc\r\nd\r\n"})
		mb := &memBuffers{docs: map[string]*view.Document{"f.txt": liveGoldenDoc(t, []byte("a\nb\nc\nd\n"))}}
		src := New(mb)
		opts := tintOpts(tintTheme())
		src.Update(doc1, opts)
		liveGoldenSettle(t, src, doc1, opts)
		mb.docs["f.txt"] = liveGoldenDoc(t, []byte("a\r\nb\r\nc\r\nd\r\n"))
		src.Update(doc2, opts)
		liveGoldenSettle(t, src, doc2, opts)
		record("live_reload_disk_restores_crlf", liveGoldenHeadBadges(src.Current(), "f.txt"))
		src.Close()
	}

	// 6. Live files with unheld base read via Options.Base (CRLF and BOM)
	for _, tc := range []struct {
		name     string
		baseText string
		newText  string
	}{
		{"live_unheld_base_via_BaseText_crlf", "a\r\nb\r\nc\r\n", "a\nB\nc\n"},
		{"live_unheld_base_via_BaseText_bom", B + "a\nb\nc\n", "a\nB\nc\n"},
	} {
		doc := buildReviewDocWithDeletes(t, map[string]string{"f.txt": "a\nb\nc\n"}, map[string]string{"f.txt": tc.newText})
		for _, it := range doc.Items {
			if fc := it.FileChange(); fc != nil {
				fc.Old.Data = nil
				fc.Old.Size = int64(len(tc.baseText))
			}
		}
		dLive := liveGoldenDoc(t, []byte(tc.newText))
		src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": dLive}})
		opts := tintOpts(tintTheme())
		opts.Base = &BaseText{
			Key: "unheld-" + tc.name,
			Read: func(context.Context, string, int64) ([]byte, error) {
				return []byte(tc.baseText), nil
			},
		}
		src.Update(doc, opts)
		liveGoldenSettle(t, src, doc, opts)
		record(tc.name, liveGoldenHeadBadges(src.Current(), "f.txt"))
		src.Close()
	}

	got := strings.Join(lines, "\n") + "\n"
	goldenPath := filepath.Join("testdata", "livehead_badges.golden")
	if os.Getenv("UPDATE_LIVEHEAD_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %d live-head badge cases to %s", len(lines), goldenPath)
		return
	}
	wantBytes, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read %s: %v", goldenPath, err)
	}
	if want := string(wantBytes); got != want {
		t.Fatalf("live head badges differ from editor golden (%s):\n--- want (editor e43fb6bfb) ---\n%s--- got (branch) ---\n%s",
			goldenPath, want, got)
	}
}
