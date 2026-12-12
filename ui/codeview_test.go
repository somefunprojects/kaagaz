package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

func addComment(t *testing.T, s *surface, d *Driver, at, body string) comments.ID {
	t.Helper()
	if at != "" { // "": what is selected now
		if err := d.GoTo(at); err != nil {
			t.Fatal(err)
		}
	}
	d.Chord('K', 0)
	d.Type(body)
	d.Key(port.KeyEnter, 0)
	s.settle()
	v := s.w.commentsBy(body)
	if len(v) != 1 {
		t.Fatalf("comment %q was not added: %q", body, s.w.Message())
	}
	return v[0].ID
}

func tinted(w *Workspace, id comments.ID) bool {
	for _, x := range w.TintedComments() {
		if x == id {
			return true
		}
	}
	return false
}

// Every commented line carries a gutter mark whose state is visible; the
// range is tinted only for the comment looked at; a press on the mark
// selects the comment in the tray; the mark moves with the text.
func TestGutterMarksOfComments(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W
	a := addComment(t, s, d, "// Dx returns", "first")
	b := addComment(t, s, d, "// Area returns", "second")
	pa, okA := w.MarkPoint(a)
	pb, okB := w.MarkPoint(b)
	if !okA || !okB {
		t.Fatalf("commented lines carry no gutter mark (%v, %v)", okA, okB)
	}
	if w.CommentMark(a) != "draft" {
		t.Fatalf("a draft's mark says %q", w.CommentMark(a))
	}
	// b was added last: selected in the tray, and the caret is on its line
	if !tinted(w, b) || tinted(w, a) {
		t.Fatalf("tinted: %v; want only the comment looked at (%s)", w.TintedComments(), b)
	}
	// the range itself is still known for both (a bar), tinted or not
	if n := len(w.CommentRanges()); n != 2 {
		t.Fatalf("%d comment ranges", n)
	}
	// a press on a's mark selects it in the tray and leaves the caret
	caret := w.cur.ed.TextView().Selections.Main().Head
	d.Click(pa, 1)
	s.frame()
	if w.TraySelected() != a || !tinted(w, a) {
		t.Fatalf("after a press on the mark: tray %q, tinted %v", w.TraySelected(), w.TintedComments())
	}
	if got := w.cur.ed.TextView().Selections.Main().Head; got != caret {
		t.Fatalf("the press on the mark moved the caret from %d to %d", caret, got)
	}
	// the pointer on the other mark tints that one too, without a press
	w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pb})
	s.frame()
	if !tinted(w, b) {
		t.Fatalf("the pointer on a mark does not tint its range: %v", w.TintedComments())
	}
	// the tray row jumps to the line (the reverse)
	ids, at, _ := w.TrayRows()
	for i, id := range ids {
		if id == b {
			d.Click(at[i], 1)
		}
	}
	s.frame()
	if got := w.SelectedText(); !strings.HasPrefix(got, "// Area returns") {
		t.Fatalf("the tray row selected %q", got)
	}
	// marks move with the text: a line typed above moves both down a row
	d.GoTo("package geometry")
	d.Type("// a line above\n")
	s.frame()
	s.frame()
	pa2, _ := w.MarkPoint(a)
	if lh := w.cur.ed.LineHeight(); pa2.Y != pa.Y+lh {
		t.Fatalf("the mark is at y %v after a line was added above; it was at %v (row %v)", pa2.Y, pa.Y, lh)
	}
	// changed: the commented text is edited
	d.GoTo("// Dx returns")
	d.Key(port.KeyRight, 0)
	d.Type("X")
	s.frame()
	if w.CommentMark(a) != "changed" {
		t.Fatalf("after an edit of the commented text the mark says %q", w.CommentMark(a))
	}
	// orphaned: the commented text is deleted; the mark stays on a line
	d.Key(port.KeyBackspace, 0)
	d.Key(port.KeyLeft, 0)
	d.Keys(port.KeyRight, port.ModShift, len("// Dx returns the width of r."))
	d.Key(port.KeyBackspace, 0)
	s.frame()
	s.frame()
	if w.CommentMark(a) != "orphaned" {
		t.Fatalf("after its text was deleted the mark says %q", w.CommentMark(a))
	}
	if _, ok := w.MarkPoint(a); !ok {
		t.Fatal("an orphaned comment has no mark")
	}
}

// codeSurface opens the loop with one saved hand edit and the review pane
// as code.
func codeSurface(t *testing.T) (*Loop, *surface, *Driver) {
	t.Helper()
	l, _ := newLoop(t)
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	d.Type("// Edited by hand.\n")
	d.Chord('S', 0)
	s.until("the review of the saved edit", func() bool { return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) == 1 })
	d.Chord('R', port.ModAlt)
	s.frame()
	s.frame()
	if !l.W.CodeView() {
		t.Fatalf("the review pane does not show the code: %q", l.W.Message())
	}
	return l, s, d
}

func dump(w *Workspace) string { return strings.Join(w.ReviewList().Dump(), "\n") }

// reviewPoint turns a point of the review list into window coordinates.
func reviewPoint(w *Workspace, p port.Point) port.Point {
	return port.Point{X: p.X + w.reviewRect().Min.X, Y: p.Y + w.reviewRect().Min.Y}
}

func onlyItem(t *testing.T, w *Workspace) (*reviewdoc.Item, view.ItemID, view.ItemID) {
	t.Helper()
	snap := w.ReviewComposite()
	if snap.Doc == nil || len(snap.Doc.Items) != 1 {
		t.Fatalf("the composite shows no single item")
	}
	it := snap.Doc.Items[0]
	head, ok := snap.Head(it.Content)
	texts := snap.Texts(it.Content)
	if !ok || len(texts) != 1 {
		t.Fatalf("item head %v, %d text items", ok, len(texts))
	}
	return it, head, texts[0]
}

func TestCodeViewShowsTheFileItselfAndTypingEditsIt(t *testing.T) {
	l, s, d := codeSurface(t)
	defer l.Close()
	w := l.W
	if err := w.ReviewComposite().Doc.Covered(); err != nil {
		t.Fatalf("the composite is not proved: %v", err)
	}
	got := dump(w)
	for _, want := range []string{"lane: ", "file: (open) geometry.go", "item: (open)", "    7\t// Edited by hand.", "    8\t// Point is a position in logical pixels."} {
		if !strings.Contains(got, want) {
			t.Fatalf("the code view lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "+// Edited") || strings.Contains(got, "@@") {
		t.Fatalf("the code view shows diff text, not the file:\n%s", got)
	}
	// the caret goes into the excerpt and typing changes the file's buffer
	_, head, text := onlyItem(t, w)
	ed := w.ReviewList().EditorOf(text)
	at := strings.Index(w.Text(), "// Edited by hand.") + len("// Edited")
	w.ReviewList().FocusItem(s.h, text)
	ed.SelectRange(s.h, at, at)
	s.frame()
	d.Type(" twice")
	s.frame()
	if !strings.Contains(w.Text(), "// Edited twice by hand.") {
		t.Fatalf("typing in the excerpt did not edit the file:\n%s", w.Text())
	}
	if !w.Document().Modified() {
		t.Fatal("the file's document is not modified")
	}
	// drift, at once: the mark control says changed and a mark is refused
	got = dump(w)
	if !strings.Contains(got, "item: (changed)") || !strings.Contains(got, "[changed since loaded]") {
		t.Fatalf("the item does not show that its lines changed:\n%s", got)
	}
	p, ok := w.ReviewList().ActionPoint(head, reviewcomp.ActMark)
	if !ok {
		t.Fatal("the mark control is not a pointer target")
	}
	d.Click(reviewPoint(w, p), 1)
	s.frame()
	// R115 review: a changed item is not ticked; the strip says why
	if sm := w.Summary(); sm.Reviewed != 0 || sm.Lapsed != 0 || !strings.Contains(w.Message(), "save to tick") {
		t.Fatalf("a changed item: %+v, %q", sm, w.Message())
	}
	// cmd-S in the excerpt saves the file; the review reloads and the item
	// can be marked with its control
	d.Chord('S', 0)
	s.until("the save and the reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Document().Modified() && !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) == 1 &&
			strings.Contains(string(snap.Doc.Items[0].Excerpts[0].Parts[0].New), "twice")
	})
	s.frame()
	_, head, _ = onlyItem(t, w)
	if got := dump(w); !strings.Contains(got, "item: (open)") || !strings.Contains(got, "// Edited twice by hand.") {
		t.Fatalf("after the save:\n%s", got)
	}
	p, _ = w.ReviewList().ActionPoint(head, reviewcomp.ActMark)
	d.Click(reviewPoint(w, p), 1)
	s.frame()
	if w.Summary().Reviewed != 1 || !strings.Contains(dump(w), "item: (done)") {
		t.Fatalf("after a press on the mark control: %+v\n%s", w.Summary(), dump(w))
	}
	// the row text stays as data (R69: not painted)
	if !strings.Contains(w.ReviewText(), "+// Edited twice by hand.") || strings.Contains(dump(w), "Plain text") {
		t.Fatalf("the review's text as data:\n%s\nthe pane:\n%s", w.ReviewText(), dump(w))
	}
}

// B2: the reader's unsaved text in an excerpt survives a reload of the
// review: the item is still the live file, shown as changed.
func TestCodeViewKeepsUnsavedTextAcrossAReload(t *testing.T) {
	l, s, d := codeSurface(t)
	defer l.Close()
	w := l.W
	_, _, text := onlyItem(t, w)
	ed := w.ReviewList().EditorOf(text)
	at := strings.Index(w.Text(), "// Edited by hand.") + len("// Edited")
	w.ReviewList().FocusItem(s.h, text)
	ed.SelectRange(s.h, at, at)
	s.frame()
	d.Type(" (unsaved)")
	s.frame()
	// another file changes on disk: the review is read again
	other := filepath.Join(w.cfg.Root, "NOTES.txt")
	if err := os.WriteFile(other, []byte("a new file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Press("ctrl-alt-L")
	s.until("the reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) >= 2
	})
	s.frame()
	w.ReviewList().ScrollToItem(w.ReviewComposite().Texts(w.ReviewComposite().ItemOf(text).Content)[0])
	s.frame()
	got := dump(w)
	if err := w.ReviewComposite().Doc.Covered(); err != nil {
		t.Fatalf("not proved after the reload: %v", err)
	}
	if !strings.Contains(got, "\t// Edited (unsaved) by hand.") {
		t.Fatalf("the unsaved text is not in a live excerpt after the reload:\n%s", got)
	}
	snap := w.ReviewComposite()
	it := snap.ItemOf(text)
	if it == nil || !snap.Drifted(it.Content) {
		t.Fatal("the item with unsaved text is not shown as changed")
	}
	var heads []string
	for i := 0; i < snap.Len(); i++ {
		if h := snap.Item(i).Head; h != nil {
			for _, c := range h.Cells {
				heads = append(heads, c.Text)
			}
		}
	}
	all := strings.Join(heads, "|")
	if strings.Contains(all, "read-only copy") {
		t.Fatalf("an item fell back to a read-only copy: %s", all)
	}
	if !strings.Contains(all, "new") || !strings.Contains(all, "changed since loaded") {
		t.Fatalf("no banner says what changed, or no pill says the item did: %s", all)
	}
}

// An agent's write shows in the excerpt as it does in the file tab, and
// removed lines are rows at their place with their base line numbers.
func TestCodeViewFollowsAnAgentWriteAndShowsRemovedLines(t *testing.T) {
	l, s, _ := codeSurface(t)
	// Changed (merge of R37 stream-b): the comment edit on type Point is now a Logic
	// item above Area; a taller window keeps Area's removed rows in view.
	s.size.Y = 1400
	s.frame()
	defer l.Close()
	w := l.W
	p := filepath.Join(w.cfg.Root, Sample)
	data, _ := os.ReadFile(p)
	out := strings.Replace(string(data), "\tw := r.Dx()\n\th := r.Dy()\n\treturn w * h\n", "\treturn r.Dx() * r.Dy()\n", 1)
	if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("the agent's write and the reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) == 2 && strings.Contains(w.Text(), "return r.Dx() * r.Dy()")
	})
	s.frame()
	if err := w.ReviewComposite().Doc.Covered(); err != nil {
		t.Fatalf("not proved: %v", err)
	}
	got := dump(w)
	for _, want := range []string{"  − \t\tw := r.Dx()", "  − \t\th := r.Dy()", "  − \t\treturn w * h", "    22\t\treturn r.Dx() * r.Dy()", "Area", "+1", "−3"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the code view lacks %q:\n%s", want, got)
		}
	}
}

// mutSnap is a composite with one item replaced: a planted defect.
type mutSnap struct {
	view.SourceSnapshot
	at   int
	with view.Item
	drop bool
}

func (m mutSnap) Len() int {
	if m.drop {
		return m.SourceSnapshot.Len() - 1
	}
	return m.SourceSnapshot.Len()
}

func (m mutSnap) Item(i int) view.Item {
	if m.drop && i >= m.at {
		return m.SourceSnapshot.Item(i + 1)
	}
	if i == m.at {
		return m.with
	}
	return m.SourceSnapshot.Item(i)
}
