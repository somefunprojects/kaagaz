package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Category 5: ui/workspace.go wiring, default Prose Mode on .md/.markdown tabs,
// 1-key per-tab Prose <-> Raw Source toggle (ctrl-alt-M), split-view shared
// Document with independent Prose/Raw sides, and review excerpts staying raw.

func TestProse1BMarkdownOpensInProseByDefault(t *testing.T) {
	files := map[string]string{
		"README.md":      "# Title\n\nSome **prose**.\n",
		"guide.markdown": "## Guide\n\nMore prose.\n",
		"main.go":        "package main\n\nfunc main() {}\n",
	}
	w, _, s := newMemWorkspace(t, files, "README.md", nil)
	s.settle()
	if !w.FileEditor().Prose || !w.FileEditor().Markdown || !w.FileEditor().Wrap {
		t.Fatalf("README.md: Prose=%v Markdown=%v Wrap=%v, want all true",
			w.FileEditor().Prose, w.FileEditor().Markdown, w.FileEditor().Wrap)
	}
	if err := w.Open(s.h, "guide.markdown", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if !w.FileEditor().Prose {
		t.Fatal("guide.markdown did not open in Prose Mode")
	}
	if err := w.Open(s.h, "main.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.FileEditor().Prose {
		t.Fatal("main.go must not enable Prose Mode")
	}
}

func TestProse1BToggleRawSourcePreservesBufferCaretAndScroll(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Document Title\n\n")
	for i := range 60 {
		b.WriteString("Paragraph line number ")
		b.WriteString(strings.Repeat("word ", 6))
		b.WriteByte('\n')
		_ = i
	}
	src := b.String()
	w, _, s := newMemWorkspace(t, map[string]string{"doc.md": src}, "doc.md", nil)
	s.size = port.Point{X: 900, Y: 400}
	s.settle()

	ed := w.FileEditor()
	if !ed.Prose {
		t.Fatal("premise: doc.md must open in Prose Mode")
	}
	docPtr := ed.Doc
	// Place caret on line 30 and scroll so line 25 is at the top.
	off := strings.Index(src, "\n\n") + 2
	for range 28 {
		off += strings.IndexByte(src[off:], '\n') + 1
	}
	ed.PutBack(off, 25)
	s.frame()
	s.frame()
	wantHead := ed.Selections().Main().Head
	wantTop := ed.TopLine()

	// Toggle Prose -> Raw Source via ctrl-alt-M.
	press(t, w, s.h, "ctrl-alt-M")
	s.frame()
	s.frame()
	if ed.Prose {
		t.Fatal("ctrl-alt-M did not switch doc.md to Raw Source Mode")
	}
	if !ed.Markdown {
		t.Fatal("Raw Source Mode must keep R83 Markdown syntax styling active")
	}
	if ed.Doc != docPtr {
		t.Fatal("toggle replaced Document instead of preserving shared buffer")
	}
	if got := ed.Selections().Main().Head; got != wantHead {
		t.Fatalf("caret moved on toggle to Raw: got %d, want %d", got, wantHead)
	}
	if got := ed.TopLine(); got != wantTop {
		t.Fatalf("scroll anchor moved on toggle to Raw: got top line %d, want %d", got, wantTop)
	}

	// Toggle Raw Source -> Prose via ctrl-alt-M again.
	press(t, w, s.h, "ctrl-alt-M")
	s.frame()
	s.frame()
	if !ed.Prose {
		t.Fatal("second ctrl-alt-M did not switch doc.md back to Prose Mode")
	}
	if got := ed.Selections().Main().Head; got != wantHead {
		t.Fatalf("caret moved on toggle back to Prose: got %d, want %d", got, wantHead)
	}
	if got := ed.TopLine(); got != wantTop {
		t.Fatalf("scroll anchor moved on toggle back to Prose: got top line %d, want %d", got, wantTop)
	}
}

func TestProse1BSplitViewIndependentToggleOneDocument(t *testing.T) {
	src := "# Split Heading\n\nBody paragraph text.\n"
	w, _, s := newMemWorkspace(t, map[string]string{"split.md": src}, "split.md", nil)
	s.size = port.Point{X: 1200, Y: 500}
	s.settle()

	leftV := w.sides[paneLeft].cur
	if leftV == nil || !leftV.ed.Prose {
		t.Fatal("premise: left tab must start in Prose Mode")
	}

	// Split tab with cmd-\ -> right side opens a second view of the same Document.
	w.Run(s.h, CmdTabSplit)
	s.frame()
	s.frame()
	rightV := w.sides[paneRight].cur
	if rightV == nil || rightV.ed == leftV.ed {
		t.Fatal("premise: cmd-\\ did not open second view on right side")
	}
	if rightV.ed.Doc != leftV.ed.Doc {
		t.Fatal("split views do not share one Document")
	}
	if !rightV.ed.Prose {
		t.Fatal("new split view did not inherit Prose Mode")
	}

	// Focus is on right side: ctrl-alt-M switches ONLY right side to Raw Source.
	press(t, w, s.h, "ctrl-alt-M")
	s.frame()
	s.frame()
	if rightV.ed.Prose {
		t.Fatal("right split view did not toggle to Raw Source Mode")
	}
	if !leftV.ed.Prose {
		t.Fatal("toggling right split view changed left split view's Prose Mode")
	}

	// Editing in right (Raw) side updates the shared Document seen by left (Prose) side.
	rightV.ed.ReplaceText(len(src), len(src), "Added line\n")
	s.frame()
	if !strings.Contains(leftV.ed.Text(), "Added line") {
		t.Fatalf("left Prose view did not see edit from right Raw view: %q", leftV.ed.Text())
	}
}

func TestProse1BReviewExcerptStaysRaw(t *testing.T) {
	// Never enable ed.Prose on view.List review excerpts even for .md files:
	// verify every text row painted by the review List keeps uniform Code row height.
	l, _, rs := foldSurface(t, 0)
	rs.frame()
	codeRowH := l.W.th.RowHeight(l.W.th.Code)
	for _, item := range l.W.ReviewList().PaintedItems() {
		if item.Head {
			continue
		}
		_, lines := l.W.ReviewList().EditorOf(item.ID).PaintedRows()
		for _, pl := range lines {
			if pl.RowH != codeRowH {
				t.Fatalf("review excerpt item %v line %d RowH=%.1f, want uniform Code RowH=%.1f (Prose leaked?)",
					item.ID, pl.Line, pl.RowH, codeRowH)
			}
		}
	}
}
