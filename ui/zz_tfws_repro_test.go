package ui

// tf-review-ws: a whitespace-only change is an ordinary diff row, and what
// the review pane shows depends only on the base and the file's text.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

const tfwsBase = "package main\n\nfunc Mul(a, b int) int {\n\tc := a * b\n\treturn c\n}\n"

// tfwsTab is the owner's file: enter inside the function left a line that
// holds only the auto-indent's tab.
const tfwsTab = "package main\n\nfunc Mul(a, b int) int {\n\tc := a * b\n\t\n\treturn c\n}\n"

// tfwsPane is every row the review pane draws, in order, as words: a
// head's cells; a live window's lines and removed rows; a copy's lines.
func tfwsPane(w *Workspace) []string {
	snap := w.ReviewComposite()
	var out []string
	for i := range snap.Len() {
		x := snap.Item(i)
		switch {
		case x.Head != nil && x.Head.Kind == view.HeadBanner && strings.HasSuffix(headWords(x.Head), " OK"):
			// what changed since the last build: of the path, not of the text
		case x.Head != nil:
			out = append(out, "head: "+headWords(x.Head))
		case x.Kind == view.TextWindow && x.Text != nil && x.Text.Doc != nil:
			buf := x.Text.Doc.Buf.Snapshot()
			text := buf.Text()
			if x.Text.Window == nil {
				out = append(out, "copy: "+text.String())
				continue
			}
			win, ok := x.Text.Window(buf)
			if !ok {
				out = append(out, "live: no window")
				continue
			}
			for l := win.First; l <= win.Last; l++ {
				for _, b := range win.Blocks {
					if b.Line == l {
						for _, r := range b.Lines {
							out = append(out, "old: "+r)
						}
					}
				}
				out = append(out, "live: "+text.Slice(text.LineStart(l), text.LineEnd(l)).String())
			}
		}
	}
	return out
}

func tfwsRig(t *testing.T) *r77Rig {
	return newR77(t, func(r *r77Rig) { r.write("main.go", tfwsBase) })
}

// The owner's screenshot: the item fell back to the review document's own
// text, "@@ base line 5 (byte 40): -0 +1 lines" and "+\t".
func TestTFWSAutoIndentTabIsAnOrdinaryRow(t *testing.T) {
	r := tfwsRig(t)
	tfwsWrite(r, tfwsTab)
	rows := tfwsPane(r.w)
	all := strings.Join(rows, "\n")
	if strings.Contains(all, "@@") || strings.Contains(all, "(byte") || strings.Contains(all, `\t`) {
		t.Fatalf("the raw form reached the default view:\n%s", all)
	}
	if !strings.Contains(all, "live: \t\n") && !strings.Contains(all, "live: \t") {
		t.Fatalf("the tab line is not an ordinary row:\n%s", all)
	}
}

// tfwsSave saves main.go's tab and reloads the review.
func tfwsSave(r *r77Rig) {
	r.t.Helper()
	ed := r.w.tabs["main.go"].ed
	if _, err := ed.Exec(paneHost{r.s.h}, "file.save", view.Args{}); err != nil {
		r.t.Fatal(err)
	}
	r.s.settle()
	r.reload()
}

// tfwsAt puts main.go's caret at the end of the first line holding s.
func tfwsAt(r *r77Rig, s string) {
	r.t.Helper()
	tb := r.w.tabs["main.go"]
	text := tb.doc.Buf.Snapshot().Text().String()
	i := strings.Index(text, s)
	if i < 0 {
		r.t.Fatalf("no %q in %q", s, text)
	}
	r.w.setFocus(r.s.h, paneLeft)
	tb.ed.SetSelection(i+len(s), i+len(s))
}

func tfwsDoc(r *r77Rig) string {
	return r.w.tabs["main.go"].doc.Buf.Snapshot().Text().String()
}

// tfwsWrite writes main.go on disk as another program would, lets the
// open tab take it in (the idle disk check), and reloads the review.
func tfwsWrite(r *r77Rig, text string) {
	r.t.Helper()
	r.write("main.go", text)
	r.w.checkDisk()
	r.s.settle()
	r.reload()
}

// tfwsWant is the pane of tfwsTab written to the disk and loaded.
func tfwsWant(t *testing.T) string {
	direct := tfwsRig(t)
	tfwsWrite(direct, tfwsTab)
	return strings.Join(tfwsPane(direct.w), "\n")
}

// Promise 1: the same base and text show the same rows, whatever path of
// edits and saves reached the text.
func TestTFWSSameTextSameRowsWhateverThePath(t *testing.T) {
	want := tfwsWant(t)

	paths := map[string]func(r *r77Rig){
		// the owner's: enter inside the function, the auto-indent's tab, save
		"enter and save": func(r *r77Rig) {
			tfwsAt(r, "\tc := a * b")
			r.s.press(port.KeyEnter, 0)
			if got := tfwsDoc(r); got != tfwsTab {
				r.t.Skipf("auto-indent no longer leaves the tab (tf-autoindent): %q", got)
			}
			tfwsSave(r)
		},
		// then a comment typed on that line and removed, saved each time
		"comment added and removed": func(r *r77Rig) {
			tfwsAt(r, "\tc := a * b")
			r.s.press(port.KeyEnter, 0)
			r.s.typ("x := 1")
			tfwsSave(r)
			for range len("x := 1") {
				r.s.press(port.KeyBackspace, 0)
			}
			if got := tfwsDoc(r); got != tfwsTab {
				r.t.Skipf("auto-indent no longer leaves the tab (tf-autoindent): %q", got)
			}
			tfwsSave(r)
		},
		"comment typed on the tab line and removed": func(r *r77Rig) {
			tfwsAt(r, "\tc := a * b")
			r.s.press(port.KeyEnter, 0)
			tfwsSave(r)
			r.s.typ("// x")
			if got := tfwsDoc(r); got != strings.Replace(tfwsTab, "\t\n", "\t// x\n", 1) {
				r.t.Fatalf("setup, typed: %q", got)
			}
			tfwsSave(r)
			tfwsAt(r, "\t// x")
			for range len("// x") {
				r.s.press(port.KeyBackspace, 0)
			}
			if got := tfwsDoc(r); got != tfwsTab {
				r.t.Fatalf("setup: %q", got)
			}
			tfwsSave(r)
		},
		// the comment removed but not saved yet: the buffer's text is the
		// owner's, the disk's is not
		"comment removed, unsaved": func(r *r77Rig) {
			tfwsAt(r, "\tc := a * b")
			r.s.press(port.KeyEnter, 0)
			r.s.typ("// x")
			tfwsSave(r)
			for range len("// x") {
				r.s.press(port.KeyBackspace, 0)
			}
			if got := tfwsDoc(r); got != tfwsTab {
				r.t.Skipf("auto-indent no longer leaves the tab (tf-autoindent): %q", got)
			}
			r.s.settle()
			// unsaved, the head rightly says so; the code rows are the text's
			code := func(rows []string) (out []string) {
				for _, l := range rows {
					if !strings.HasPrefix(l, "head: ") {
						out = append(out, l)
					}
				}
				return out
			}
			if got, want := strings.Join(code(tfwsPane(r.w)), "\n"), strings.Join(code(strings.Split(tfwsWant(r.t), "\n")), "\n"); got != want {
				r.t.Errorf("unsaved, drawn:\n%s\nwant:\n%s", got, want)
			}
			tfwsSave(r)
		},
		"another text on disk first": func(r *r77Rig) {
			tfwsWrite(r, strings.Replace(tfwsTab, "\t\n", "\t// x\n", 1))
			tfwsWrite(r, tfwsTab)
		},
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			r := tfwsRig(t)
			path(r)
			if got := strings.Join(tfwsPane(r.w), "\n"); got != want {
				t.Fatalf("drawn:\n%s\nwant, as written directly:\n%s", got, want)
			}
		})
	}
}
