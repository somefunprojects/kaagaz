package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// R83 with R84: a comment on a styled markdown line anchors that line and
// its bytes, and styling alone never makes a press refuse.
const mdFile = "# A heading here\n\nSome **bold** prose and `code`, with [a link](u).\n\n| col a | col b |\n|---|---|\n| row a | row b |\n\n- an *item* here\n"

func TestMdCommentOnStyledLines(t *testing.T) {
	for _, needle := range []string{"heading here", "bold** prose", "row a", "item* here"} {
		t.Run(needle, func(t *testing.T) {
			w, _, s := gatedWorkspace(t, map[string]string{"n.md": mdFile})
			w.Event(s.h, port.FocusEvent{Focused: true})
			s.settle()
			if err := w.Open(s.h, "n.md", nil); err != nil {
				t.Fatal(err)
			}
			s.settle()
			if !w.cur.ed.Markdown || !w.cur.ed.Wrap {
				t.Fatal("a markdown file is not styled and wrapped")
			}
			p := rev2gPoint(t, s, needle)
			s.driver().Click(p, 1)
			s.driver().Chord('K', 0)
			if w.comp == nil {
				t.Fatalf("cmd-K on %q opened no box: %q", needle, w.Message())
			}
			line := mdFile[:strings.Index(mdFile, needle)]
			line = mdFile[strings.LastIndexByte(line, '\n')+1:]
			line = line[:strings.IndexByte(line, '\n')]
			if q := w.comp.sel.Quote; !strings.Contains(line, q) && !strings.Contains(q, line) {
				t.Errorf("the box quotes %q, want the line %q", q, line)
			}
		})
	}
}

func TestMdClicksUnderAStream(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{"n.md": "first line\n" + mdFile})
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if err := w.Open(s.h, "n.md", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.settle()
	p := rev2gPoint(t, s, "bold** prose")
	want := strings.Count(("first line\n" + mdFile)[:strings.Index("first line\n"+mdFile, "bold** prose")], "\n")
	line, n := rev8gStreamClicks(t, w, s, p)
	if line != want || n != 1 {
		t.Errorf("under an agent's stream, a click on a bold line: caret on line %d after %d press(es) (%q)", line+1, n, w.Message())
	}
}
