package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZCRLFTopBoundaryEditDriftsAndOpensFold checks Open Question (b) and the
// promise that any byte change to any shown line (including the first) drifts
// the item and reopens its fold.
//
// shown.holds computes a = fs[0].Start - len(sh.pre) and checks that
// text[a:fs[0].Start] == sh.pre (and a == 0 when sh.bof), but when sh.bof is
// false it never verifies that a starts at a line boundary (a == 0 or
// text[a-1] == '\n'). Prepending bytes (e.g. "// " or a lone '\r') at the start
// of the first shown line, or deleting '\n' / "\r\n" of the unshown line above
// to join it with the first shown line, shifts fs[0].Start and a together so
// sh.holds stays true: Drifted stays false, ReviewedDrifted stays 0, and a
// folded item stays folded over the edit.
func TestZZCRLFTopBoundaryEditDriftsAndOpensFold(t *testing.T) {
	apply := func(t *testing.T, vd *view.Document, start, end int, text string) {
		t.Helper()
		bs := vd.Buf.Snapshot()
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: start, End: end, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name string
		eol  string
	}{
		{"crlf", "\r\n"},
		{"lf", "\n"},
	} {
		makeText := func(changed int) string {
			lines := make([]string, 20)
			for i := range lines {
				lines[i] = fmt.Sprintf("line%02d", i)
			}
			if changed >= 0 {
				lines[changed] = fmt.Sprintf("changed%02d", changed)
			}
			return strings.Join(lines, tc.eol) + tc.eol
		}

		edits := []struct {
			name string
			edit func(t *testing.T, vd *view.Document)
		}{
			{
				name: "prepend_text_to_first_shown_line",
				edit: func(t *testing.T, vd *view.Document) {
					p := strings.Index(vd.Buf.Snapshot().Text().String(), "line05")
					apply(t, vd, p, p, "// ")
				},
			},
			{
				name: "prepend_lone_cr_to_first_shown_line",
				edit: func(t *testing.T, vd *view.Document) {
					p := strings.Index(vd.Buf.Snapshot().Text().String(), "line05")
					apply(t, vd, p, p, "\r")
				},
			},
			{
				name: "delete_lf_above_first_shown_line",
				edit: func(t *testing.T, vd *view.Document) {
					// Deletes '\n' of unshown line04, joining line04 with first shown line05
					// (on CRLF this leaves lone '\r': "line04\rline05\r\n").
					p := strings.Index(vd.Buf.Snapshot().Text().String(), "line05")
					apply(t, vd, p-1, p, "")
				},
			},
			{
				name: "delete_eol_above_first_shown_line",
				edit: func(t *testing.T, vd *view.Document) {
					p := strings.Index(vd.Buf.Snapshot().Text().String(), "line05")
					apply(t, vd, p-len(tc.eol), p, "")
				},
			},
		}

		for _, ed := range edits {
			t.Run(tc.name+"/"+ed.name, func(t *testing.T) {
				doc, vd, bufs := buildReviewDocSplit(t, "f.txt", makeText(-1), makeText(8), false)
				doc.Items[0].State = reviewdoc.Reviewed
				cid := doc.Items[0].Content
				src := New(bufs)
				t.Cleanup(src.Close)
				o := Options{Context: 3}
				s := src.Update(doc, o)
				if s.Drifted(cid) || s.ReviewedDrifted() != 0 {
					t.Fatalf("premise: unedited %s drifted before edit (Drifted=%v ReviewedDrifted=%d)", tc.name, s.Drifted(cid), s.ReviewedDrifted())
				}
				o.Fold = map[reviewdoc.ContentID]bool{cid: true}
				o.FoldSig = map[reviewdoc.ContentID][32]byte{cid: s.LiveSig(cid)}
				s = src.Update(doc, o)
				head, ok := s.Head(cid)
				if !ok {
					t.Fatal("premise: no head")
				}
				idx, ok := s.Index(head)
				if !ok {
					t.Fatal("premise: head not indexed")
				}
				if !s.Item(idx).Head.Folded {
					t.Fatal("premise: item not folded")
				}

				ed.edit(t, vd)

				if !s.Drifted(cid) {
					t.Errorf("%s/%s: first shown line changed but Drifted=false, want true", tc.name, ed.name)
				}
				if got := s.ReviewedDrifted(); got != 1 {
					t.Errorf("%s/%s: ReviewedDrifted()=%d, want 1", tc.name, ed.name, got)
				}
				if s.Item(idx).Head.Folded {
					t.Errorf("%s/%s: folded item stayed folded after first shown line changed", tc.name, ed.name)
				}
			})
		}
	}
}
