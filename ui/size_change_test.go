package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// R78 5: a size change is a relayout, and what was painted at the old size
// is not painted at the new.

func (r *sizeRig) caret() port.CaretGeom {
	r.t.Helper()
	g, ok := r.w.TextInput().CaretGeom()
	if !ok {
		r.t.Fatal("no caret")
	}
	return g
}

func (r *sizeRig) caretInView(what string) {
	r.t.Helper()
	r.frame()
	g, box := r.caret(), r.w.rectOf(r.w.target())
	if g.Baseline < box.Min.Y || g.Baseline > box.Max.Y {
		r.t.Fatalf("%s: the caret's line is out of view: %v not in %v", what, g.Baseline, box)
	}
}

func TestASizeChangeKeepsCaretSelectionAndPlace(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		for _, line := range []int{3, 40, 120} {
			t.Run(fmt.Sprint(wrap, line), func(t *testing.T) {
				w, r := sizedWorkspace(t, 14, nil)
				ed := w.FileEditor()
				ed.Wrap = wrap
				at := 0
				text := ed.Text()
				for range line {
					at += strings.IndexByte(text[at:], '\n') + 1
				}
				ed.SelectRange(paneHost{r.h}, at, at+5)
				r.frame()
				r.frame()
				before := r.caret()
				r.driver().Chord('=', 0)
				r.frame()
				after := r.caret()
				row := w.Theme().RowHeight(w.Theme().Code)
				// the same row of the pane; the pane's header grew by a px or two
				if d := after.Baseline - before.Baseline; d > row || d < -row {
					t.Fatalf("the caret's line moved from %v to %v", before.Baseline, after.Baseline)
				}
				for _, size := range []float32{32, 10, 23, 14} {
					r.zoomTo(size)
					s := ed.Selections().Main()
					if s.From() != at || s.To() != at+5 {
						t.Fatalf("the selection became %d..%d", s.From(), s.To())
					}
					r.caretInView(fmt.Sprint("at ", size))
				}
			})
		}
	}
}

func TestASizeChangeKeepsTheTopLineWhenTheCaretIsAway(t *testing.T) {
	w, r := sizedWorkspace(t, 14, nil)
	f := w.fileRect()
	mid := port.Point{X: (f.Min.X + f.Max.X) / 2, Y: (f.Min.Y + f.Max.Y) / 2}
	w.Event(r.h, port.ScrollEvent{Pos: mid, Delta: port.Point{Y: 80*21 + 7}})
	r.frame()
	top := w.FileEditor().TopLine()
	if top < 60 {
		t.Fatalf("premise: the wheel went to line %d", top)
	}
	for _, size := range []float32{20, 32, 10, 14} {
		r.zoomTo(size)
		if got := w.FileEditor().TopLine(); got != top {
			t.Fatalf("at %v the top line went from %d to %d", size, top, got)
		}
	}
}

func TestAnUnwrappedViewKeepsItsColumn(t *testing.T) {
	w, r := sizedWorkspace(t, 14, nil)
	r.driver().Key(port.KeyDown, port.ModCmd)
	r.driver().Type(strings.Repeat("x", 300))
	r.frame()
	for _, size := range []float32{15, 32, 10, 14} {
		r.zoomTo(size)
		g, f := r.caret(), w.fileRect()
		if g.X < f.Min.X || g.X > f.Max.X {
			t.Fatalf("at %v the caret's column is out of view: %v not in %v", size, g.X, f)
		}
	}
}

func TestAHiddenTabKeepsItsPlaceOverSeveralChanges(t *testing.T) {
	w, r := sizedWorkspace(t, 14, nil)
	a := w.FileEditor()
	at := strings.Index(a.Text()[900:], "func") + 900
	a.SelectRange(paneHost{r.h}, at, at)
	r.frame()
	before := r.caret()
	if err := w.Open(r.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if w.FileEditor() == a {
		t.Fatal("premise: the other file is not shown")
	}
	r.zoomTo(20)
	r.zoomTo(32)
	r.zoomTo(15)
	if err := w.Open(r.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()
	after := r.caret()
	if d, row := after.Baseline-before.Baseline, w.Theme().RowHeight(w.Theme().Code); d > 2*row || d < -2*row {
		t.Fatalf("the hidden tab's caret line moved from %v to %v", before.Baseline, after.Baseline)
	}
	if a.Selections().Main().Head != at {
		t.Fatal("the hidden tab's caret moved")
	}
}

// A press before the next frame is aimed at the frame on screen (R36).
func TestPressBeforeTheNextFrameIsWhereTheScreenShows(t *testing.T) {
	_, plain := sizedWorkspace(t, 14, nil)
	_, zoomed := sizedWorkspace(t, 14, nil)
	f := plain.w.fileRect()
	p := port.Point{X: f.Min.X + 180, Y: f.Min.Y + 8.5*21}
	zoomed.driver().Chord('=', 0)
	zoomed.driver().Chord('=', 0)
	plain.driver().Click(p, 1)
	zoomed.driver().Click(p, 1)
	a, b := plain.w.FileEditor().Selections().Main().Head, zoomed.w.FileEditor().Selections().Main().Head
	if a != b || a == 0 {
		t.Fatalf("the press landed at %d, on screen it was at %d", b, a)
	}
	zoomed.wantSize("then the frame", 16)
}

func TestADragGoesOnOverASizeChange(t *testing.T) {
	w, r := sizedWorkspace(t, 14, nil)
	f := w.fileRect()
	ev := func(k port.PointerKind, dy float32) {
		w.Event(r.h, port.PointerEvent{Kind: k, Clicks: 1, Pos: port.Point{X: f.Min.X + 180, Y: f.Min.Y + dy}})
	}
	ev(port.PointerPress, 30)
	anchor := w.FileEditor().Selections().Main().Head
	ev(port.PointerDrag, 120)
	r.driver().Chord('=', 0)
	ev(port.PointerDrag, 140)
	r.frame()
	ev(port.PointerDrag, 300)
	r.frame()
	ev(port.PointerRelease, 300)
	r.frame()
	s := w.FileEditor().Selections().Main()
	if s.From() != anchor || s.To() <= anchor {
		t.Fatalf("the drag from %d selects %d..%d", anchor, s.From(), s.To())
	}
}

func TestAComposingBoxAndItsCompositionSurvive(t *testing.T) {
	w, r := sizedWorkspace(t, 14, nil)
	d := r.driver()
	d.Chord('K', 0)
	d.Type("naïve 中文 and a long draft that has to wrap again at a larger size of text ")
	ti := w.TextInput()
	a, _ := ti.Selection()
	ti.ReplaceText(a, a, "にほん")
	ti.SetMarkedRange(a, a+3)
	r.frame()
	text := w.comp.ed.Text()
	for _, size := range []float32{32, 10, 14} {
		r.zoomTo(size)
		if w.comp == nil || w.comp.ed.Text() != text {
			t.Fatalf("at %v the box lost its text", size)
		}
		if s, e, ok := w.TextInput().MarkedRange(); !ok || s != a || e != a+3 {
			t.Fatalf("at %v the composition is %d..%d %v", size, s, e, ok)
		}
		r.caretInView(fmt.Sprint("composing at ", size))
	}
}

func TestADraftFocusLossAndAnAgentsEditOverASizeChange(t *testing.T) {
	_, r := playedLoop(t, 14)
	w, d := r.w, r.driver()
	drafts := w.Summary().Drafts
	w.setFocus(r.h, paneLeft)
	if err := d.GoTo("func Dist"); err != nil {
		t.Fatal(err)
	}
	d.Chord('=', 0)
	w.Event(r.h, port.FocusEvent{Focused: false})
	d.Chord('=', 0)
	w.poke() // the agent edits
	r.settle()
	w.Event(r.h, port.FocusEvent{Focused: true})
	r.settle()
	r.wantSize("over a focus loss and an edit", 16)
	if w.Summary().Drafts != drafts {
		t.Fatalf("drafts: %d, then %d", drafts, w.Summary().Drafts)
	}
	if line := w.FileEditor().TextView(); !strings.Contains(line.Text.Line(line.Text.OffsetToPoint(line.Selections.Main().Head).Line).String(), "func Dist") {
		t.Fatal("the caret left its line")
	}
	r.caretInView("after the agent's edit")
	d.Chord('R', port.ModAlt)
	d.Press("ctrl-alt-L")
	d.Chord('=', 0)
	r.settle()
	r.wantSize("over a reload", 17)
}

func TestTheDropdownStaysOnItsRows(t *testing.T) {
	_, r := playedLoop(t, 14)
	w := r.w
	w.openDrop(r.h, w.cfg.Root)
	r.settle()
	for i := range 80 {
		w.dropdown.rows = append(w.dropdown.rows, dirRow{name: fmt.Sprint("f", i), text: fmt.Sprint("f", i)})
	}
	r.frame()
	w.scrollDrop(r.h, 20*w.th.Space.NoticeRow)
	r.frame()
	top := w.dropdown.scroll / w.th.Space.NoticeRow
	r.driver().Chord('=', 0)
	r.frame()
	if !w.dropdown.open() {
		t.Fatal("the size key closed the dropdown")
	}
	if got := w.dropdown.scroll / w.th.Space.NoticeRow; got < top-1 || got > top+1 {
		t.Fatalf("the dropdown went from row %v to %v", top, got)
	}
}

func TestTheReviewKeepsTheRowRead(t *testing.T) {
	r := threeItems(t, 1)
	w := r.w
	l := w.ReviewList()
	texts := w.ReviewComposite().Texts(r.content(1))
	if len(texts) == 0 {
		t.Fatal("premise: no text")
	}
	l.ScrollToItemAt(texts[0], view.ToUnits(30*21))
	r.frames()
	where := func() []string { return l.Dump() }
	before := where()
	if len(before) < 3 {
		t.Fatal("premise: nothing in view")
	}
	for range 6 {
		r.s.driver().Chord('=', 0)
		r.s.frame()
	}
	r.frames()
	after := where()
	i := slices.Index(before, after[0])
	if i < 0 || i > 3 {
		t.Fatalf("the reader was at %q, now at %q", before[0], after[0])
	}
}

// R115: the subtests of receipts at a size (marked, not read) are gone; a
// mark aimed at an old frame and marks over size changes stay.
func TestMarksAcrossASizeChange(t *testing.T) {
	t.Run("after a paint that shows it all", func(t *testing.T) {
		r := threeItems(t, -1)
		r.s.driver().Chord('=', 0)
		r.s.size.Y = 9000
		r.frames()
		r.w.markItem(r.w.ReviewComposite().Doc.Items[0])
		r.want(0, reviewdoc.Reviewed, true)
	})
	t.Run("a press on a mark between a host's change and its frame", func(t *testing.T) {
		r := threeItems(t, -1)
		p, ok := r.w.ReviewMarkPoint(0)
		if !ok {
			t.Fatal("premise: no mark control")
		}
		r.w.SetTheme(view.Theme{Code: port.FontSpec{Size: 20}})
		r.s.driver().Click(p, 1)
		for i, it := range r.w.ReviewComposite().Doc.Items {
			if it.State == reviewdoc.Reviewed && i != 0 { // R115: item 0 is ticked (it was marked, not read); no other item is
				t.Fatalf("item %d became %v from a press aimed at the old frame", i, it.State)
			}
		}
	})
	t.Run("a theme of the same size keeps them", func(t *testing.T) {
		r := threeItems(t, -1)
		r.w.SetTheme(view.Theme{Light: true})
		r.frames()
		r.w.markItem(r.w.ReviewComposite().Doc.Items[0])
		r.want(0, reviewdoc.Reviewed, true)
	})
	t.Run("a key at its bound keeps them", func(t *testing.T) {
		r := threeItems(t, -1)
		for range 30 {
			r.s.driver().Chord('=', 0)
		}
		r.s.size.Y = 9000
		r.frames()
		r.s.driver().Chord('=', 0)
		r.w.markItem(r.w.ReviewComposite().Doc.Items[0])
		r.want(0, reviewdoc.Reviewed, true)
	})
	t.Run("marks and folds stay", func(t *testing.T) {
		r := threeItems(t, -1)
		r.w.markItem(r.w.ReviewComposite().Doc.Items[0])
		r.frames()
		r.want(0, reviewdoc.Reviewed, true)
		for _, k := range []rune("==--=0") {
			r.s.driver().Chord(k, 0)
			r.frames()
		}
		r.want(0, reviewdoc.Reviewed, true)
	})
}

// N lines is of the text (R70).
func TestAFoldsLinesDoNotChangeWithTheSize(t *testing.T) {
	r := threeItems(t, 1)
	r.s.size.Y = 9000
	r.frames()
	r.w.markItem(r.w.ReviewComposite().Doc.Items[1])
	r.s.size.Y = 1400
	r.frames()
	said := func() string {
		snap := r.w.ReviewComposite()
		h := snap.Item(headIndex(snap, r.head(1))).Head
		if !h.Folded {
			t.Fatal("the fold opened")
		}
		return h.Cells[len(h.Cells)-1].Text
	}
	before := said()
	for range 12 {
		r.s.driver().Chord('=', 0)
		r.s.frame()
	}
	r.frames()
	if got := said(); got != before {
		t.Fatalf("%q became %q", before, got)
	}
	if err := r.w.ReviewComposite().Doc.Covered(); err != nil {
		t.Fatal(err)
	}
}

func TestUndoAfterASizeChange(t *testing.T) {
	for _, framed := range []bool{false, true} {
		t.Run(fmt.Sprint("framed ", framed), func(t *testing.T) {
			w, r := sizedWorkspace(t, 14, nil)
			ed, f := w.FileEditor(), w.fileRect()
			at := 0
			low := int(f.Dy()/21) - 3
			for range low {
				at += strings.IndexByte(ed.Text()[at:], '\n') + 1
			}
			ed.SelectRange(paneHost{r.h}, at, at)
			r.frame()
			r.driver().Type("EDIT")
			r.frame()
			text := ed.Text()
			ed.SelectRange(paneHost{r.h}, 0, 0) // the change is low in view, the caret at the top
			r.frame()
			for range 18 {
				r.driver().Chord('=', 0)
			}
			if framed {
				r.frame()
			}
			r.driver().Chord('Z', 0)
			if ed.Text() == text {
				t.Fatal("R110: first cmd-Z after a size change did not undo")
			}
		})
	}
}

func TestAPendingDefinitionEndsWithASizeKey(t *testing.T) {
	for _, zoom := range []bool{false, true} {
		r := newDefRig(t)
		was := r.w.cur
		a := r.click("Helper")
		if zoom {
			r.driver().Chord('=', 0)
		}
		a.answer <- defAt("b.go")
		r.settle()
		if landed := r.w.cur != was; landed == zoom {
			t.Fatalf("a size key %v, and the definition landed %v (R72)", zoom, landed)
		}
	}
}

func TestTheDividerLeavesRoomForCode(t *testing.T) {
	_, r := playedLoop(t, 14)
	r.w.cur.ed.Wrap = true
	r.w.setFocus(r.h, paneLeft)
	for _, size := range scanSizes {
		r.zoomTo(size)
		for _, split := range []float32{0.15, 0.85} {
			for _, x := range []float32{1280, 800} {
				r.size = port.Point{X: x, Y: 900}
				r.w.split = split
				r.frame()
				r.frame()
				r.checkRoom(fmt.Sprint("the divider at ", split, " of ", x, " at ", size))
			}
		}
		r.w.split, r.size = 0.5, port.Point{X: 1280, Y: 900}
		r.frame()
		if t.Failed() {
			return
		}
	}
}

// Deep inside a wrapped line any step keeps the row that was at the top:
// the list's rebuild (a theme, R77's plain line) doesn't hold the line's
// start in its place (rev12d, promise 4).
func TestABigStepKeepsTheByteInsideAWrappedLine(t *testing.T) {
	for _, host := range []bool{false, true} {
		for _, to := range []float32{15, 22, 32, 10} {
			l, _ := newLoop(t)
			t.Cleanup(func() { l.Close() })
			r := newSizeRig(t, l.W)
			r.settle()
			w, d := l.W, r.driver()
			if err := d.GoTo("// Empty reports"); err != nil {
				t.Fatal(err)
			}
			d.Type("// " + rev12dWords(1500) + "\n")
			d.Chord('S', 0)
			for end := time.Now().Add(20 * time.Second); w.Busy() || w.Document().Modified() || len(w.ReviewItems()) == 0; {
				if time.Now().After(end) {
					t.Fatal("premise: no review of the long line")
				}
				r.frame()
				time.Sleep(5 * time.Millisecond)
			}
			w.setFocus(r.h, paneRight)
			r.settle()
			box := w.reviewRect()
			w.Event(r.h, port.ScrollEvent{Pos: port.Point{X: (box.Min.X + box.Max.X) / 2, Y: box.Min.Y + 100}, Delta: port.Point{Y: 1800}})
			r.frame()
			was, last := rev12dWordsIn(r, w.reviewRect())
			if was < 150 || last < was {
				t.Fatalf("premise: the reader is at word %d..%d", was, last)
			}
			if host {
				th := w.Theme()
				th.Code.Size = to
				w.SetTheme(th)
			} else {
				for range 22 {
					if w.codeSize < to {
						d.Chord('=', 0)
					} else if w.codeSize > to {
						d.Chord('-', 0)
					}
				}
			}
			r.frame()
			r.frame()
			now, _ := rev12dWordsIn(r, w.reviewRect())
			if off := now - was; off < -24 || off > 24 {
				t.Errorf("host %v, to %v: the top was word %d and is %d", host, to, was, now)
			}
		}
	}
}
