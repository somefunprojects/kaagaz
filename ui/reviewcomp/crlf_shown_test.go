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

// TestCRLFShownEndingsAndBoundaries verifies the unified terminator-inclusive
// window boundary rule across CRLF, mixed endings, LF, no trailing newline,
// and lone '\r' files: unedited never drifts, any shown-line edit (including
// adding/removing only '\r' on the last shown line) drifts, and hidden-line
// edits never drift.
func TestCRLFShownEndingsAndBoundaries(t *testing.T) {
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

	t.Run("all_crlf_last_shown_cr_edit_drifts_hidden_does_not", func(t *testing.T) {
		const n = 20
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", icr8CRLF(n), icr8CRLF(n, 8), false)
		doc.Items[0].State = reviewdoc.Reviewed
		cid := doc.Items[0].Content
		src := New(bufs)
		t.Cleanup(src.Close)
		s := src.Update(doc, Options{Context: 3})
		if s.Drifted(cid) || s.ReviewedDrifted() != 0 {
			t.Fatalf("unedited CRLF drifted: Drifted=%v ReviewedDrifted=%d", s.Drifted(cid), s.ReviewedDrifted())
		}

		// Hidden line 12 (outside [5, 11]): removing '\r' must not drift.
		txt := vd.Buf.Snapshot().Text().String()
		pHidden := strings.Index(txt, "line12\r\n") + len("line12")
		apply(t, vd, pHidden, pHidden+1, "")
		if s.Drifted(cid) || s.ReviewedDrifted() != 0 {
			t.Errorf("removing '\\r' on hidden line 12 drifted item")
		}
		apply(t, vd, pHidden, pHidden, "\r")

		// Last shown context line 11: removing '\r' must drift, restoring clears it.
		txt = vd.Buf.Snapshot().Text().String()
		pLast := strings.Index(txt, "line11\r\n") + len("line11")
		apply(t, vd, pLast, pLast+1, "")
		if !s.Drifted(cid) || s.ReviewedDrifted() != 1 {
			t.Errorf("removing '\\r' on last shown line 11: Drifted=%v ReviewedDrifted=%d, want true/1", s.Drifted(cid), s.ReviewedDrifted())
		}
		apply(t, vd, pLast, pLast, "\r")
		if s.Drifted(cid) || s.ReviewedDrifted() != 0 {
			t.Errorf("restoring '\\r' on line 11: Drifted=%v ReviewedDrifted=%d, want false/0", s.Drifted(cid), s.ReviewedDrifted())
		}
	})

	t.Run("lf_adding_cr_on_last_shown_line_drifts", func(t *testing.T) {
		lines := make([]string, 20)
		for i := range lines {
			lines[i] = fmt.Sprintf("line%02d", i)
		}
		base := strings.Join(lines, "\n") + "\n"
		lines[8] = "changed08"
		now := strings.Join(lines, "\n") + "\n"
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", base, now, false)
		doc.Items[0].State = reviewdoc.Reviewed
		cid := doc.Items[0].Content
		src := New(bufs)
		t.Cleanup(src.Close)
		s := src.Update(doc, Options{Context: 3})
		if s.Drifted(cid) || s.ReviewedDrifted() != 0 {
			t.Fatalf("unedited LF drifted")
		}
		pLast := strings.Index(now, "line11\n") + len("line11")
		apply(t, vd, pLast, pLast, "\r")
		if !s.Drifted(cid) || s.ReviewedDrifted() != 1 {
			t.Errorf("adding '\\r' to last shown LF line 11: Drifted=%v ReviewedDrifted=%d, want true/1", s.Drifted(cid), s.ReviewedDrifted())
		}
	})

	t.Run("mixed_endings_and_lone_cr", func(t *testing.T) {
		base := "l0\r\nl1\nl2\rinline\nl3\r\nl4\nl5\r\nl6\nl7\r\nl8\n"
		now := strings.Replace(base, "l4\n", "CHG4\n", 1)
		doc, vd, bufs := buildReviewDocSplit(t, "m.txt", base, now, false)
		doc.Items[0].State = reviewdoc.Reviewed
		cid := doc.Items[0].Content
		src := New(bufs)
		t.Cleanup(src.Close)
		s := src.Update(doc, Options{Context: 2})
		if s.Drifted(cid) || s.ReviewedDrifted() != 0 {
			t.Fatalf("unedited mixed+lone-CR drifted: Drifted=%v ReviewedDrifted=%d", s.Drifted(cid), s.ReviewedDrifted())
		}
		// Remove the lone '\r' inside shown context line 2 ("l2\rinline\n").
		pLone := strings.Index(now, "\rinline")
		apply(t, vd, pLone, pLone+1, "")
		if !s.Drifted(cid) || s.ReviewedDrifted() != 1 {
			t.Errorf("removing lone '\\r' in shown context did not drift")
		}
	})

	t.Run("no_trailing_newline_eof_boundary", func(t *testing.T) {
		for _, eol := range []string{"\n", "\r\n"} {
			name := "lf"
			if eol == "\r\n" {
				name = "crlf"
			}
			t.Run(name, func(t *testing.T) {
				base := strings.Join([]string{"l0", "l1", "l2", "l3", "l4", "l5"}, eol) // no trailing newline
				now := strings.Replace(base, "l3", "CHG3", 1)
				doc, vd, bufs := buildReviewDocSplit(t, "eof.txt", base, now, false)
				doc.Items[0].State = reviewdoc.Reviewed
				cid := doc.Items[0].Content
				src := New(bufs)
				t.Cleanup(src.Close)
				// Context 2 below l3 reaches l5 (no trailing newline) -> sh.eof must be true.
				s := src.Update(doc, Options{Context: 2})
				if s.Drifted(cid) || s.ReviewedDrifted() != 0 {
					t.Fatalf("unedited no-trailing-newline (%s) drifted", name)
				}
				// Appending bytes to l5 (painted) must drift.
				n0 := vd.Buf.Snapshot().Text().Len()
				apply(t, vd, n0, n0, "X")
				if !s.Drifted(cid) || s.ReviewedDrifted() != 1 {
					t.Errorf("appending to last line without trailing newline (%s) did not drift", name)
				}
				apply(t, vd, n0, n0+1, "")
				if s.Drifted(cid) || s.ReviewedDrifted() != 0 {
					t.Errorf("undoing append (%s) stayed drifted", name)
				}
				// Appending a newline to l5 (adding a terminator to a painted line) must also drift.
				apply(t, vd, n0, n0, eol)
				if !s.Drifted(cid) || s.ReviewedDrifted() != 1 {
					t.Errorf("adding trailing %q to painted EOF line did not drift", name)
				}
			})
		}
	})
}

// TestCRLFFoldOpensOnLastShownLineEndingEdit verifies LiveSig and
// changedUnderFold stay aligned with shownOf: removing '\r' from a folded
// CRLF item's last shown context line both drifts it and changes LiveSig so
// the fold reopens, while removing '\r' on a hidden line keeps it folded.
func TestCRLFFoldOpensOnLastShownLineEndingEdit(t *testing.T) {
	const n = 20
	doc, vd, bufs := buildReviewDocSplit(t, "f.txt", icr8CRLF(n), icr8CRLF(n, 8), false)
	cid := doc.Items[0].Content
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	src.Update(doc, o)
	o.Fold = map[reviewdoc.ContentID]bool{cid: true}
	o.FoldSig = map[reviewdoc.ContentID][32]byte{cid: src.Current().LiveSig(cid)}
	src.Update(doc, o)
	folded := func() bool {
		s := src.Current()
		head, ok := s.Head(cid)
		if !ok {
			t.Fatal("premise: no head")
		}
		idx, ok := s.Index(head)
		if !ok {
			t.Fatal("premise: head not indexed")
		}
		return s.Item(idx).Head != nil && s.Item(idx).Head.Folded
	}
	if !folded() {
		t.Fatal("premise: item not folded")
	}

	removeCR := func(line string) {
		t.Helper()
		bs := vd.Buf.Snapshot()
		p := strings.Index(bs.Text().String(), line+"\r\n") + len(line)
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: p, End: p + 1})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
			t.Fatal(err)
		}
	}

	// Hidden line 12: removing '\r' keeps the fold closed.
	removeCR("line12")
	if !folded() {
		t.Errorf("removing '\\r' on hidden line 12 unexpectedly opened fold")
	}

	// Last shown context line 11: removing '\r' must drift and open the fold.
	removeCR("line11")
	if !src.Current().Drifted(cid) {
		t.Fatal("premise: removing '\\r' on line 11 did not drift item")
	}
	if folded() {
		t.Errorf("folded CRLF item stayed folded after '\\r' was removed from its last shown line 11")
	}
}
