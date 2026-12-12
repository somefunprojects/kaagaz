package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// Review of the pane, round 2 (adversarial). Promise: nothing a reviewer
// marks can differ from what was painted.
//
// The workspace takes a finished reload in at the end of every event
// (Workspace.event calls poll), not only in a frame. So between two frames
// the composite, the plain text and the removed rows can all become another
// document's while the screen still shows the last one. The pointer's press
// on a mark control is checked against the frame (codeAction: List.Painted);
// these paths are not.

// pumpUnpainted lets the workspace take in what happened off the UI
// goroutine WITHOUT painting: events that change nothing (the pointer moved
// outside every pane), as a window delivers them between two frames.
func pumpUnpainted(t *testing.T, s *surface, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !cond(); {
		if time.Now().After(end) {
			t.Fatalf("waited in vain for %s: %q", what, s.w.Message())
		}
		s.w.Event(s.h, port.FocusEvent{Focused: true})
		time.Sleep(2 * time.Millisecond)
	}
}

func rewriteSample(t *testing.T, w *Workspace, old, neu string) {
	t.Helper()
	p := filepath.Join(w.cfg.Root, Sample)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("the sample does not hold %q", old)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(data), old, neu, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// cmd-E (the key for the mark control) marks the item of the composite as
// it is now. The last frame showed "// Edited by hand."; an agent's write
// made the item "// Deleted the check." and the reload landed before the
// next frame. The key marks lines that were never on the screen.
func TestZZPanerev2KeyMarksWhatNoFramePainted(t *testing.T) {
	l, s, d := codeSurface(t)
	defer l.Close()
	w := l.W
	it, _, text := onlyItem(t, w)
	w.ReviewList().FocusItem(s.h, text)
	s.frame()
	s.frame()
	painted := dump(w)
	if !strings.Contains(painted, "// Edited by hand.") {
		t.Fatalf("the frame does not show the item:\n%s", painted)
	}
	was := it.Content

	rewriteSample(t, w, "// Edited by hand.\n", "// Deleted the check.\n")
	pumpUnpainted(t, s, "the reload, with no frame", func() bool {
		doc := w.ReviewComposite().Doc
		return !w.Busy() && doc != nil && len(doc.Items) == 1 && doc.Items[0].Content != was
	})
	if p, ok := w.ReviewList().Painted().(*reviewcomp.Snapshot); !ok || p == nil || p.Doc == nil || p.Doc.Items[0].Content != was {
		t.Fatal("a frame was painted since: the test does not hold its premise")
	}

	d.Press("ctrl-alt-E") // the key, before any frame
	if got := w.Summary().Reviewed; got != 0 {
		t.Fatalf("cmd-E marked %d item whose lines no frame has painted: the screen still shows\n%s\nand the item marked is %q",
			got, painted, w.ReviewComposite().Doc.Items[0].Excerpts[0].Parts[0].New)
	}
}

// (TestZZPanerev2TextPaneMarksWhatNoFramePainted deleted with the plain-text
// pane: its m key on the pane's buffer is gone; the key path left, cmd-E on
// the List, is the test above.)

// A press on a removed row is aimed at the row the last frame painted. The
// comment is made on the row of that number in the composite as it is NOW:
// after a reload that no frame has shown, another removed line of the base.
func TestZZPanerev2BaseCommentLandsOnTheRowPressed(t *testing.T) {
	l, s, d := codeSurface(t)
	// Changed (merge of R37 stream-b): the comment edit on type Point is now a Logic
	// item above Area; a taller window keeps Area's removed rows in view.
	s.size.Y = 1400
	s.frame()
	defer l.Close()
	w := l.W
	rewriteSample(t, w, "\tw := r.Dx()\n\th := r.Dy()\n\treturn w * h\n", "\treturn r.Dx() * r.Dy()\n")
	s.until("the write and the reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) == 2 && strings.Contains(w.Text(), "return r.Dx() * r.Dy()")
	})
	s.frame()
	s.frame()
	at, ok := w.CodeRemovedPoint("h := r.Dy()")
	if !ok {
		t.Fatalf("no removed row in view:\n%s", dump(w))
	}
	docWas := w.ReviewComposite().Doc

	// the agent puts the first removed line back: the removed run is now
	// "h := r.Dy()", "return w * h", one row shorter
	rewriteSample(t, w, "\treturn r.Dx() * r.Dy()\n", "\tw := r.Dx()\n\treturn r.Dx() * r.Dy()\n")
	pumpUnpainted(t, s, "the reload, with no frame", func() bool {
		doc := w.ReviewComposite().Doc
		return !w.Busy() && doc != nil && doc != docWas && strings.Contains(w.Text(), "\tw := r.Dx()\n\treturn r.Dx() * r.Dy()")
	})

	d.Click(at, 1) // the press on the row that shows "h := r.Dy()"
	if w.Composing() {
		d.Type("why is this line gone?")
		d.Key(port.KeyEnter, 0)
	}
	s.frame()
	for _, v := range l.Book.ListBase("") {
		if v.Anchor.Quote != "\th := r.Dy()\n" {
			t.Fatalf("pressed on the removed row that showed %q; the comment is on %q", "\th := r.Dy()", v.Anchor.Quote)
		}
	}
}
