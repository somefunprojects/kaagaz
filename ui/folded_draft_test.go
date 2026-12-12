package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

func addLineDraft(t *testing.T, l *Loop, line int, body string) comments.ID {
	t.Helper()
	bs := l.W.Document().Buf.Snapshot()
	a, z := bs.Text().LineStart(line), bs.Text().LineEnd(line)
	v, err := l.Book.Add(Sample, comments.Selection{Rev: uint64(bs.Rev()), Start: a, End: z, Quote: bs.Text().Slice(a, z).String()}, body, comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	l.W.bookChanged()
	return v.ID
}

// A draft on an added or a context line inside a fold keeps its row, and a
// press on the row shows it in the file's tab, which folds nothing.
func TestDraftOnAFoldedFileLineKeepsItsTrayRow(t *testing.T) {
	for _, c := range []struct{ name, line string }{{"added", "// Edited by hand."}, {"context", "// Point is"}} {
		t.Run(c.name, func(t *testing.T) {
			l, s, d := codeSurface(t)
			defer l.Close()
			w := l.W
			_, head, body := onlyItem(t, w)
			bs := w.Document().Buf.Snapshot()
			text := bs.Text().String()
			line := strings.Count(text[:strings.Index(text, c.line)], "\n")
			id := addLineDraft(t, l, line, "inside the fold")
			s.frame()
			if _, ok := w.CodeMarkOf(id); !ok {
				t.Fatal("premise: no mark on the open item")
			}
			w.codeAction(s.h, head, reviewcomp.ActMark)
			s.frame()
			if !foldedItems(w.ReviewComposite())[body] {
				t.Fatal("premise: the mark did not fold the item")
			}
			_, _, last, ok := w.ReviewComposite().Home(Sample, bs, line, line)
			if !ok {
				t.Fatal("premise: no excerpt holds the line")
			}
			var newer []comments.ID
			for ln := range trayMax + 2 { // outside the fold
				newer = append(newer, addLineDraft(t, l, last+1+ln, "another draft"))
			}
			w.traySel = newer[0] // another old row is selected
			s.frame()
			ids, at, _ := w.TrayRows()
			k := slices.Index(ids, id)
			if k < 0 {
				t.Fatalf("no row for the folded draft among %d", len(ids))
			}
			d.Click(at[k], 1)
			s.frame()
			m := w.FileEditor().Selections().Main()
			if got := w.Document().Buf.Snapshot().Text().Slice(min(m.Anchor, m.Head), max(m.Anchor, m.Head)).String(); !strings.HasPrefix(got, c.line) {
				t.Errorf("the row does not show the draft's line: %q", got)
			}
			if _, ok := w.FileEditor().MarkPoint(string(id)); !ok {
				t.Error("the row shows no mark in the file")
			}
		})
	}
}

// A press on the row of a removed line's draft opens the fold and shows the
// line, also when it is further down its item than the pane is tall. It
// marks nothing, and until a frame paints the rows none is seen by it: the
// fold is one of a new run's load, whose record has only the head.
func TestPressOnAFoldedRemovedLineDraftShowsIt(t *testing.T) {
	for _, c := range []struct {
		name  string
		added int
	}{{"short item", 0}, {"long item", 70}} {
		t.Run(c.name, func(t *testing.T) {
			l, o, s := foldSurface(t, 0)
			defer func() { l.Close() }()
			w, d := l.W, s.driver()
			d.Chord('R', port.ModAlt)
			s.size.Y = 4000 // all of it is painted, so the mark is a read one
			s.frame()
			p := filepath.Join(w.cfg.Root, Sample)
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			const old = "\tw := r.Dx()\n\th := r.Dy()\n\treturn w * h\n"
			out := strings.Replace(string(data), old, strings.Repeat("\t_ = r.Dx()\n", c.added)+"\tw := r.Dx()\n\treturn w * r.Dy()\n", 1)
			if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
				t.Fatal(err)
			}
			s.until("the reload", func() bool {
				return !w.Busy() && strings.Contains(w.Text(), "return w * r.Dy()") && len(w.ReviewItems()) >= 2
			})
			s.frame()
			at, ok := w.CodeRemovedPoint("h := r.Dy()")
			if !ok {
				t.Fatalf("premise: no removed row:\n%s", dump(w))
			}
			d.Click(at, 1)
			d.Type("why inline?")
			d.Key(port.KeyEnter, 0)
			s.frame()
			vs := l.Book.ListBase("")
			if len(vs) != 1 {
				t.Fatalf("premise: %d drafts on removed lines", len(vs))
			}
			id := vs[0].ID
			snap := w.ReviewComposite()
			body, ok := snap.BaseHome(vs[0].Path, vs[0].Start)
			if !ok {
				t.Fatal("premise: no home")
			}
			it := snap.ItemOf(body)
			head, _ := snap.Head(it.Content)
			w.codeAction(s.h, head, reviewcomp.ActMark)
			s.frame()
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			again, err := OpenLoop(o)
			if err != nil {
				t.Fatal(err)
			}
			l, w = again, again.W
			s = newSurface(t, w)
			s.size.Y = 700
			s.c.keep = true
			d = s.driver()
			s.settle()
			s.frame()
			snap = w.ReviewComposite()
			if body, ok = snap.BaseHome(vs[0].Path, vs[0].Start); !ok {
				t.Fatal("premise: no home after the restart")
			}
			it = snap.ItemOf(body)
			if !foldedItems(w.ReviewComposite())[body] {
				t.Fatalf("premise: no fold: %q", w.Message())
			}
			ids, rows, _ := w.TrayRows()
			k := slices.Index(ids, id)
			if k < 0 {
				t.Fatal("no row for the folded draft")
			}
			if !slices.ContainsFunc(s.c.texts, func(x string) bool { return strings.HasSuffix(x, " removed") }) {
				t.Error("the row of a folded draft on a removed line does not say removed")
			}
			reviewed := w.Summary().Reviewed
			d.Click(rows[k], 1) // R115: the paint record (unseen counts) is gone
			for range 3 {
				s.frame()
			}
			if foldedItems(w.ReviewComposite())[body] {
				t.Fatal("the press left the item folded")
			}
			if _, ok := w.CodeMarkOf(id); !ok {
				t.Errorf("the press does not show the draft:\n%s", dump(w))
			}
			if n := w.Summary().Reviewed; n != reviewed {
				t.Errorf("%d reviewed after the press, was %d", n, reviewed)
			}
		})
	}
}
