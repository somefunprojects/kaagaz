package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// Review of the pane, round 2 (adversarial). A comment on removed lines is
// shown only as a mark beside its removed row (basecomments.go baseIn: the
// comment's first byte must be in a block of removed rows of a live
// excerpt). When the change no longer removes that line (the agent put it
// back, or the user did), the comment is still a draft in the Book, still
// counted ("1 in the draft batch") and still sealed and sent by cmd-enter;
// but it has no mark in the review pane, no mark in the file pane and no row
// in the tray (once the banner's OK has put the old item's ghost away). The
// user sends words he can no longer see, find or delete.
func TestZZPanerev2BaseCommentStaysVisibleWhenItsLinesComeBack(t *testing.T) {
	l, s, d := codeSurface(t)
	// Changed (merge of R37 stream-b): the comment edit on type Point is now a Logic
	// item above Area; a taller window keeps Area's removed rows in view.
	s.size.Y = 1400
	s.frame()
	defer l.Close()
	w := l.W
	p := filepath.Join(w.cfg.Root, Sample)
	orig, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	rewriteSample(t, w, "\tw := r.Dx()\n\th := r.Dy()\n\treturn w * h\n", "\treturn r.Dx() * r.Dy()\n")
	s.until("the write and the reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) == 2 && strings.Contains(w.Text(), "return r.Dx() * r.Dy()")
	})
	s.frame()
	at, ok := w.CodeRemovedPoint("h := r.Dy()")
	if !ok {
		t.Fatalf("no removed row in view:\n%s", dump(w))
	}
	d.Click(at, 1)
	s.frame()
	d.Type("why inline?")
	d.Key(port.KeyEnter, 0)
	s.frame()
	s.frame()
	vs := l.Book.ListBase("")
	if len(vs) != 1 {
		t.Fatalf("%d comments on removed lines: %q", len(vs), w.Message())
	}
	id := vs[0].ID
	if _, ok := w.ReviewList().MarkPoint(string(id)); !ok {
		t.Fatalf("the comment has no mark on its removed row:\n%s", dump(w))
	}

	// the lines come back: the change removes nothing there any more
	if err := os.WriteFile(p, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("the lines back and the reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) == 1 && strings.Contains(w.Text(), "\th := r.Dy()\n")
	})
	s.frame()
	s.frame()

	if w.drafts() != 1 {
		t.Fatalf("drafts %d: the premise is that the comment is still to be sent", w.drafts())
	}
	// the banner's OK puts the ghost of the old item away (if one was left)
	w.codeAction(s.h, 0, reviewcomp.ActDismiss)
	s.frame()
	s.frame()
	if strings.Contains(dump(w), "−") {
		t.Fatalf("removed rows are still shown:\n%s", dump(w))
	}
	_, inReview := w.ReviewList().MarkPoint(string(id))
	_, inFile := w.MarkPoint(id)
	ids, _, _ := w.TrayRows()
	inTray := slices.Contains(ids, id)
	if !inReview && !inFile && !inTray {
		t.Fatalf("the draft %q on removed line %q is counted (%d in the draft batch) and cmd-enter sends it, but nothing on the screen shows it: no mark in the review pane, none in the file pane, no tray row:\n%s",
			vs[0].Body, vs[0].Anchor.Quote, w.drafts(), dump(w))
	}
}
