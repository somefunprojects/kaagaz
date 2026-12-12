package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// TestZZElsewhereReview3RefsListTitleCutReadsAsRefs: the defs-only list's
// title now starts with the cue ("refs need gopls: definitions of Helper").
// The tab label is cut in the middle and the pane header at its end, so in
// a two-pane window of 720 or 800 px (13 pt), once the 6 s strip note is
// gone, what is left on screen is "refs …" and "refs n…Helper" (or
// "refs need …" and "refs nee… Helper"): neither says definitions nor
// gopls, and the cut keeps exactly "refs … Helper". Definitions that read
// as references are what the fallback rules out.
func TestZZElsewhereReview3RefsListTitleCutReadsAsRefs(t *testing.T) {
	for _, x := range []float32{720, 800} {
		r := newRefsRig(t, landFiles())
		a := r.run(CmdReferences, "Helper")
		a.answer <- elsewhereRefsResult(declB, declC)
		r.settle()
		if r.w.Multibuffer() == nil {
			t.Fatal("no list for two definitions")
		}
		r.size = port.Point{X: x, Y: 600}
		now := time.Now()
		r.c.keep = true
		r.w.Frame(r.h, port.FrameInfo{Now: now, Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
		r.c.texts = r.c.texts[:0]
		r.w.Frame(r.h, port.FrameInfo{Now: now.Add(msgFor + time.Second), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
		ok := false
		for _, s := range r.c.texts {
			if strings.Contains(s, "gopls") || strings.Contains(s, "def") {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%v px, two panes, after the strip note: nothing painted says definitions or gopls; painted %q", x, relevant(r.c.texts))
		}
	}
}
