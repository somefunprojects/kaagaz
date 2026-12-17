package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Restated under the front's ruling (t3/conflict-names-file): a hidden file side's
// warning ("CONFLICT") in LayoutFile or narrow one-pane collapse is carried to the
// key line with that file's name ("a.go: CONFLICT"), never bare under an unrelated
// shown tab.

type fcDraw struct {
	text string
	pt   port.Point
}

type fcCanvas struct {
	testCanvas
	stack []port.Point
	tx    port.Point
	draws []fcDraw
}

func (c *fcCanvas) PushClip(r port.Rect) {
	c.testCanvas.PushClip(r)
	c.stack = append(c.stack, c.tx)
}

func (c *fcCanvas) PushTransform(a port.Affine) {
	c.testCanvas.PushTransform(a)
	c.stack = append(c.stack, c.tx)
	c.tx.X += a.C
	c.tx.Y += a.F
}

func (c *fcCanvas) Pop() {
	c.testCanvas.Pop()
	if n := len(c.stack); n > 0 {
		c.tx = c.stack[n-1]
		c.stack = c.stack[:n-1]
	}
}

func (c *fcCanvas) Glyphs(l *port.ShapedLine, from, to int, pt port.Point, col port.Color) {
	c.testCanvas.Glyphs(l, from, to, pt, col)
	if from >= 0 && to <= len(l.Text) && from <= to {
		c.draws = append(c.draws, fcDraw{
			text: l.Text[from:to],
			pt:   port.Point{X: pt.X + c.tx.X, Y: pt.Y + c.tx.Y},
		})
	}
}

func fcFrame(w *Workspace, h port.Host, now time.Time, size port.Point) *fcCanvas {
	c := &fcCanvas{}
	c.keep = true
	w.Frame(h, port.FrameInfo{Now: now, Size: size, Scale: 2}, c, testShaper{W: 8})
	return c
}

func fcIn(c *fcCanvas, r port.Rect) []string {
	var out []string
	for _, d := range c.draws {
		if in(r, d.pt) {
			out = append(out, d.text)
		}
	}
	return out
}

func fcWarnOnHint(texts, warnWords []string) (string, bool) {
	for _, s := range texts {
		for _, w := range warnWords {
			if w != "" && strings.Contains(s, w) {
				return s, true
			}
		}
	}
	return "", false
}

// A hidden file tab's disk-conflict warning ("CONFLICT") is carried to the key
// line with the file's name ("a.go: CONFLICT") while viewing an unrelated results
// tab in one-pane LayoutFile or collapsed narrow split mode, never bare.
func TestZZRev3FileCarryHiddenSide(t *testing.T) {
	makeWarn := func(t *testing.T) (*Workspace, *surface, []string) {
		t.Helper()
		w, s, _ := newSearchIn(t, map[string]string{
			"a.go": searchA,
			"b.go": "beta one\nbeta two\n",
		})
		s.size = port.Point{X: 1100, Y: 900}
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()

		// Create a non-text disk conflict on a.go (on paneLeft).
		tb := w.tabs["a.go"]
		if tb == nil {
			t.Fatal("premise: a.go not open")
		}
		bs := tb.doc.Buf.Snapshot()
		n := bs.Text().Len()
		cs, err := change.New(n, change.Replace{Start: n, End: n, Text: "unsaved\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(w.cfg.Root, "a.go"), []byte("\x00\x01\x02 binary"), 0o644); err != nil {
			t.Fatal(err)
		}
		tb.doc.CheckDisk()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			s.frame()
			if _, warn := tb.ed.Notes(); warn {
				break
			}
		}
		notes, warn := tb.ed.Notes()
		if !warn {
			t.Fatalf("premise: expected warning on a.go, got notes=%q warn=%v", notes, warn)
		}
		// The conflict's passing note (pollTab) may arrive on a later frame;
		// let it settle before the subtest clears/lapses it, as carried warnings
		// give way while a passing note has the key line (ui/DECISIONS.md).
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && (tb.doc.Busy() || tb.lastNote != tb.doc.MergeNote()); time.Sleep(5 * time.Millisecond) {
			s.frame()
		}
		s.frame()
		words := append([]string{notes}, tb.ed.NotesAlts()...)
		return w, s, words
	}

	t.Run("layout_file_over_results_tab", func(t *testing.T) {
		w, s, warnWords := makeWarn(t)
		now := time.Now()
		w.msg, w.msgAt = "", now.Add(-msgFor-time.Hour)
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneRight)

		c := fcFrame(w, s.h, now, port.Point{X: 1100, Y: 900})
		if visible(w.lay.body[paneLeft]) || w.lay.head[paneLeft].Dx() > 0 {
			t.Fatalf("premise: expected paneLeft hidden in LayoutFile, got head=%v body=%v",
				w.lay.head[paneLeft], w.lay.body[paneLeft])
		}
		hint := fcIn(c, w.lay.hint)
		got, carried := fcWarnOnHint(hint, warnWords)
		if !carried {
			t.Fatalf("hidden file tab a.go on paneLeft not carried onto results tab's key line: %q", hint)
		}
		if !strings.HasPrefix(got, "a.go: ") {
			t.Fatalf("hidden file tab a.go on paneLeft carried warning %q without its file name onto results tab's key line: %q", got, hint)
		}
	})

	t.Run("narrow_collapsed_over_results_tab", func(t *testing.T) {
		w, s, warnWords := makeWarn(t)
		now := time.Now()
		w.msg, w.msgAt = "", now.Add(-msgFor-time.Hour)
		w.cfg.Layout = LayoutSplit
		w.focusSide(s.h, paneRight)

		collapseW := 2*(6*w.th.Space.Side) + w.th.Space.Divider
		c := fcFrame(w, s.h, now, port.Point{X: collapseW - 1, Y: 900})
		if visible(w.lay.body[paneLeft]) || w.lay.head[paneLeft].Dx() > 0 {
			t.Fatalf("premise: expected paneLeft collapsed at W=%v, got head=%v body=%v",
				collapseW-1, w.lay.head[paneLeft], w.lay.body[paneLeft])
		}
		hint := fcIn(c, w.lay.hint)
		got, carried := fcWarnOnHint(hint, warnWords)
		if !carried {
			t.Fatalf("collapsed file tab a.go on paneLeft not carried onto results tab's key line: %q", hint)
		}
		if !strings.HasPrefix(got, "a.go: ") {
			t.Fatalf("collapsed file tab a.go on paneLeft carried warning %q without its file name onto results tab's key line: %q", got, hint)
		}
	})
}
