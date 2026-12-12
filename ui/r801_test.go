package ui

// R80.1: cmd-K after a press in the review pane that
// was not on code never comments on the line the code caret was left on.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/pairwise"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

const (
	r801Old  = "package a\n\n// héllo 世界 one\n// keep\n// old line\n// tail\n\nvar A = 1\n"
	r801New  = "package a\n\n// héllo 世界 two\n// keep\n// tail\n\nvar A = 1\n"
	r801Code = "héllo 世界 two"
)

type r801Rig struct {
	t    *testing.T
	l    *Loop
	w    *Workspace
	s    *surface
	root string
	code port.Point // on the line the caret is left on
}

func newR801(t *testing.T) *r801Rig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	commit, err := NewScratchWorkspace(root, map[string]string{"a.go": r801Old, "b.txt": "b one\nb keep\n"})
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.go": r801New, "b.txt": "b two\nb keep\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: commit, Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r := &r801Rig{t: t, l: l, w: l.W, root: root}
	r.s = newSurface(t, l.W)
	r.w.Event(r.s.h, port.FocusEvent{Focused: true})
	r.s.settle()
	r.s.until("the review", func() bool { return r.w.CodeView() && len(r.w.ReviewItems()) >= 2 && !r.w.Busy() })
	r.goTo(r801Code)
	r.code = r.caretPoint()
	return r
}

func (r *r801Rig) frames() {
	for range 3 {
		r.s.frame()
	}
}

func (r *r801Rig) goTo(needle string) {
	r.t.Helper()
	if err := r.w.CodeGoTo(r.s.h, needle); err != nil {
		r.t.Fatal(err)
	}
	r.frames()
}

func (r *r801Rig) caretPoint() port.Point {
	r.t.Helper()
	g, ok := r.w.paneList().TextInput().CaretGeom()
	if !ok {
		r.t.Fatal("premise: the caret is not in view")
	}
	return reviewPoint(r.w, port.Point{X: g.X + 1, Y: g.Baseline - 2})
}

func (r *r801Rig) press(p port.Point, clicks int) {
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: clicks})
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
}

func (r *r801Rig) cmdK() { r.s.driver().Chord('K', 0) }

func (r *r801Rig) stroke(k port.Key, m port.Mods) { r.s.driver().Key(k, m) }

func (r *r801Rig) refused(when string) {
	r.t.Helper()
	before := r.w.Summary().Comments
	r.cmdK()
	if r.w.comp != nil {
		r.t.Fatalf("%s: cmd-K opened a box on %q (draft %q)", when, r.w.comp.sel.Quote, r.w.comp.edit)
	}
	want := "cmd-K comments on code: click a code line first"
	if r.w.caretOnFoldedHead() { // a mark folded the item (R69a): the sentence says so (stage 0 part 3, last round)
		want = r.w.foldedNoComment()
	}
	if r.w.Message() != want {
		r.t.Fatalf("%s: cmd-K said %q, want %q", when, r.w.Message(), want)
	}
	if n := r.w.Summary().Comments; n != before {
		r.t.Fatalf("%s: %d comments, were %d", when, n, before)
	}
}

func (r *r801Rig) commentsOn(when, quote string) {
	r.t.Helper()
	r.cmdK()
	if r.w.comp == nil {
		r.t.Fatalf("%s: cmd-K opened no box: %q", when, r.w.Message())
	}
	if !strings.Contains(r.w.comp.sel.Quote, quote) {
		r.t.Fatalf("%s: the box is on %q, want %q", when, r.w.comp.sel.Quote, quote)
	}
}

func (r *r801Rig) draft(text string) {
	r.t.Helper()
	r.commentsOn("premise", r801Code)
	r.s.driver().Type(text)
	r.stroke(port.KeyEnter, 0)
	if r.w.comp != nil || r.w.Summary().Drafts != 1 {
		r.t.Fatalf("premise: no draft: %q", r.w.Message())
	}
	r.frames()
}

// onRow is a point on header row id that is none of its controls.
func (r *r801Rig) onRow(id view.ItemID) port.Point {
	r.t.Helper()
	l := r.w.paneList()
	rc, ok := l.ItemRect(id)
	if !ok {
		r.t.Fatalf("premise: row %d is not painted", id)
	}
	return reviewPoint(r.w, port.Point{X: rc.Max.X - 40, Y: rc.Max.Y - 3})
}

func (r *r801Rig) rowOf(kind view.HeadKind) port.Point {
	r.t.Helper()
	snap := r.w.ReviewComposite()
	for i := range snap.Len() {
		if it := snap.Item(i); it.Head != nil && it.Head.Kind == kind {
			return r.onRow(it.ID)
		}
	}
	r.t.Fatalf("premise: no row of kind %v", kind)
	return port.Point{}
}

func (r *r801Rig) control(action string) port.Point {
	r.t.Helper()
	snap := r.w.ReviewComposite()
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Head == nil {
			continue
		}
		for _, c := range it.Head.Cells {
			if strings.HasPrefix(c.Action, action) && (action != reviewcomp.ActMark || c.Action == action) {
				if p, ok := r.w.ReviewList().ActionPoint(it.ID, c.Action); ok {
					return reviewPoint(r.w, p)
				}
			}
		}
	}
	r.t.Fatalf("premise: no control %q", action)
	return port.Point{}
}

func (r *r801Rig) head() port.Point { return r.rowOf(view.HeadItem) }

func (r *r801Rig) removed() port.Point {
	r.t.Helper()
	p, ok := r.w.CodeRemovedPoint("old line")
	if !ok {
		r.t.Fatal("premise: no removed row")
	}
	return p
}

func (r *r801Rig) write(name, text string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, name), []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.w.CheckDisk(name)
	r.s.until("the edit", func() bool {
		t := r.w.tabs[name]
		return t != nil && t.doc.Buf.Snapshot().Text().String() == text
	})
	r.s.settle()
}

func (r *r801Rig) reload() {
	r.t.Helper()
	n := r.w.rv.loads
	r.w.Run(r.s.h, CmdReviewReload)
	// a review behind a multibuffer is not shown: the reload waits for it
	// to be shown (reviewShown), and what is typed meanwhile is the point
	r.s.until("the reload", func() bool { return (r.w.rv.loads > n || r.w.ReviewDue()) && !r.w.Busy() })
	r.frames()
}

var r801Presses = []struct {
	name string
	at   func(r *r801Rig) port.Point
}{
	{"notice", func(r *r801Rig) port.Point { return r.rowOf(view.HeadNotice) }},
	{"lane", func(r *r801Rig) port.Point { return r.rowOf(view.HeadLane) }},
	{"file", func(r *r801Rig) port.Point { return r.rowOf(view.HeadFile) }},
	{"item head", (*r801Rig).head},
	{"More", func(r *r801Rig) port.Point { return r.control(reviewcomp.ActClaim) }},
	{"mark", func(r *r801Rig) port.Point { return r.control(reviewcomp.ActMark) }},
	{"mark file", func(r *r801Rig) port.Point { return r.control(reviewcomp.ActMarkFile) }},
	{"mark lane", func(r *r801Rig) port.Point { return r.control(reviewcomp.ActMarkLane) }},
	{"empty space", func(r *r801Rig) port.Point {
		p := port.Point{X: r.w.reviewRect().Min.X + 80, Y: r.w.reviewRect().Max.Y - 3}
		l := r.w.ReviewList()
		for _, id := range l.Visible() {
			if rc, ok := l.ItemRect(id); ok && reviewPoint(r.w, rc.Max).Y > p.Y {
				r.t.Fatal("premise: no empty space")
			}
		}
		return p
	}},
	{"pane title", func(r *r801Rig) port.Point {
		b := r.w.reviewTitleRect()
		return port.Point{X: b.Min.X + 20, Y: (b.Min.Y + b.Max.Y) / 2}
	}},
	{"lane strip", func(r *r801Rig) port.Point {
		b := r.w.lay.lanes
		if b.Dy() <= 0 {
			r.t.Fatal("premise: no lane strip")
		}
		return port.Point{X: b.Min.X + 4, Y: (b.Min.Y + b.Max.Y) / 2}
	}},
}

func TestR801NoBoxAfterAPressOffCode(t *testing.T) {
	states := []struct {
		name string
		set  func(r *r801Rig)
	}{
		{"caret", func(*r801Rig) {}},
		{"selection", func(r *r801Rig) {
			r.stroke(port.KeyRight, port.ModShift)
			r.stroke(port.KeyRight, port.ModShift)
			r.frames()
		}},
		{"draft on the line", func(r *r801Rig) { r.draft("why two?") }},
		{"typing just before", func(r *r801Rig) {
			r.s.driver().Type("x")
			r.frames()
		}},
	}
	for _, p := range r801Presses {
		for _, st := range states {
			t.Run(p.name+"/"+st.name, func(t *testing.T) {
				r := newR801(t)
				st.set(r)
				at := p.at(r)
				r.press(at, 1)
				r.refused("before the next frame")
				r.frames()
				r.refused("after a frame")
			})
		}
	}
}

func TestR801NoBoxAfterARemovedRowsBox(t *testing.T) {
	r := newR801(t)
	r.press(r.removed(), 1)
	if r.w.comp == nil || r.w.comp.base == nil {
		t.Fatalf("a press on a removed row opened no box on it: %q", r.w.Message())
	}
	r.cmdK() // already commenting
	if r.w.comp == nil || r.w.comp.base == nil {
		t.Fatal("cmd-K left the removed row's box")
	}
	r.stroke(port.KeyEscape, 0)
	r.frames()
	r.refused("after the removed row's box closed")
}

func TestR801AMarkOrItsBoxNeverSetsIt(t *testing.T) {
	for _, off := range []bool{false, true} {
		for _, what := range []string{"mark", "box"} {
			r := newR801(t)
			r.draft("why two?")
			id := r.w.TraySelected()
			mark, ok := r.w.CodeMarkOf(id)
			if !ok {
				t.Fatal("premise: no gutter mark")
			}
			at := mark
			if what == "box" {
				r.press(mark, 1)
				r.frames()
				var box port.Rect
				for _, h := range r.w.box.hits {
					if h.pane == paneRight {
						box = h.r
					}
				}
				if box.Dy() <= 0 {
					t.Fatal("premise: the box is not painted")
				}
				fe, _ := r.w.ReviewList().Focused()
				vt, _ := r.w.ReviewList().TextOrigin(fe)
				// left of the box's parts: the box's room, no part of it
				at = reviewPoint(r.w, port.Point{X: box.Min.X - 2, Y: vt + (box.Min.Y+box.Max.Y)/2})
			}
			r.goTo("var A")
			if off {
				r.press(r.head(), 1)
			}
			r.press(at, 1)
			if off {
				r.refused("a " + what + " after a head: the caret is still where it was left")
			} else {
				r.commentsOn("a "+what+" moves no caret and sets nothing", "var A")
			}
		}
	}
}

func TestR801NoBoxAfterAPressOnLoading(t *testing.T) {
	r := newR801(t)
	doc := r.w.rv.code.doc
	r.w.rv.code.doc = nil // no document is shown: the pane is its note
	r.press(port.Point{X: r.w.reviewRect().Min.X + 40, Y: r.w.reviewRect().Min.Y + 20}, 1)
	r.w.rv.code.doc = doc
	r.refused("the document back after a press on the pane's note")
}

func TestR801TheSelectionStaysAndCopies(t *testing.T) {
	for _, p := range r801Presses[:4] {
		t.Run(p.name, func(t *testing.T) {
			r := newR801(t)
			r.stroke(port.KeyRight, port.ModShift)
			r.stroke(port.KeyRight, port.ModShift)
			r.frames()
			want := r.w.SelectedText()
			_, ed := r.w.ReviewList().Focused()
			sel := ed.Selections().Main()
			tv := ed.TextView()
			if sel.Empty() {
				t.Fatalf("premise: no selection (%q)", want)
			}
			r.press(p.at(r), 1)
			r.refused("with a selection")
			r.s.h.clip = ""
			r.s.driver().Chord('C', 0)
			if got, text := r.s.h.clip, tv.Text.Slice(sel.From(), sel.To()).String(); got != text {
				t.Fatalf("cmd-C copied %q, want %q", got, text)
			}
			r.refused("after cmd-C")
		})
	}
}

func TestR801WhatDoesNotPutTheCaretInCode(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *r801Rig)
	}{
		{"release outside", func(r *r801Rig) {
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: r.head(), Clicks: 1})
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: r.code})
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: r.code})
		}},
		{"wheel", func(r *r801Rig) {
			r.w.Event(r.s.h, port.ScrollEvent{Pos: r.code, Delta: port.Point{Y: 8}})
		}},
		{"pointer move", func(r *r801Rig) {
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerMove, Pos: r.code})
		}},
		{"agent edit above", func(r *r801Rig) { r.write("a.go", "// agent\n"+r801New) }},
		{"agent takes the caret's line out", func(r *r801Rig) { r.write("a.go", strings.Replace(r801New, "// héllo 世界 two\n", "", 1)) }},
		{"agent reverts the caret's item", func(r *r801Rig) {
			r.write("a.go", r801Old)
			r.reload()
		}},
		{"reload", func(r *r801Rig) { r.reload() }},
		{"More and Less", func(r *r801Rig) {
			r.press(r.control(reviewcomp.ActClaim), 1)
			r.frames()
			r.press(r.control(reviewcomp.ActClaim), 1)
		}},
		{"window focus out and back", func(r *r801Rig) {
			r.w.Event(r.s.h, port.FocusEvent{Focused: false})
			r.frames()
			r.w.Event(r.s.h, port.FocusEvent{Focused: true})
		}},
		{"cmd-1, cmd-2", func(r *r801Rig) {
			r.s.driver().Chord('\\', port.ModAlt)
			r.frames()
			r.s.driver().Chord('R', port.ModAlt)
		}},
		{"a press in the file, cmd-2", func(r *r801Rig) {
			r.press(port.Point{X: r.w.fileRect().Min.X + 120, Y: r.w.fileRect().Min.Y + 8}, 1)
			r.frames()
			r.s.driver().Chord('R', port.ModAlt)
		}},
		{"copy", func(r *r801Rig) { r.s.driver().Chord('C', 0) }},
		{"save", func(r *r801Rig) { r.s.driver().Chord('S', 0) }},
		{"a modifier alone", func(r *r801Rig) { r.w.Event(r.s.h, port.Stroke{Key: port.KeyNone, Mods: port.ModCmd}) }},
		{"undo with nothing to undo", func(r *r801Rig) { r.s.driver().Chord('Z', 0) }},
		{"paste asked, not landed", func(r *r801Rig) { r.s.driver().Chord('V', 0) }},
		{"the platform echoes the selection", func(r *r801Rig) {
			ti := r.w.TextInput()
			a, b := ti.Selection()
			ti.SetSelection(a, b)
		}},
		{"more lines", func(r *r801Rig) { r.w.Run(r.s.h, CmdExcerptBelow) }},
		{"the caret's item marked and folded", func(r *r801Rig) { r.s.driver().Press("ctrl-alt-E") }},
		{"fold reviewed", func(r *r801Rig) { r.w.Run(r.s.h, CmdFoldReviewed) }},
		{"theme", func(r *r801Rig) { r.w.applyTheme(r.w.th) }},
		{"a larger size (R78)", func(r *r801Rig) { r.s.driver().Chord('=', 0) }},
		{"a smaller size (R78)", func(r *r801Rig) { r.s.driver().Chord('-', 0) }},
		{"another scale", func(r *r801Rig) {
			r.w.Frame(r.s.h, port.FrameInfo{Size: r.s.size, Scale: 1}, r.s.c, testShaper{W: 8})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newR801(t)
			r.press(r.head(), 1)
			c.do(r)
			r.frames()
			r.refused(c.name)
		})
	}
}

func TestR801CodeAgainCommentsAsBefore(t *testing.T) {
	for _, c := range []struct {
		name, quote string
		do          func(r *r801Rig)
	}{
		{"press", r801Code, func(r *r801Rig) { r.press(r.code, 1) }},
		{"double click", "", func(r *r801Rig) { r.press(r.code, 2) }},
		{"drag", "", func(r *r801Rig) {
			to := port.Point{X: r.code.X + 40, Y: r.code.Y}
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: r.code, Clicks: 1})
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: to})
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: to})
		}},
		{"shift-press", "", func(r *r801Rig) {
			p := port.Point{X: r.code.X + 40, Y: r.code.Y}
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Mods: port.ModShift})
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		}},
		{"down", "keep", func(r *r801Rig) { r.stroke(port.KeyDown, 0) }},
		{"right", r801Code, func(r *r801Rig) { r.stroke(port.KeyRight, 0) }},
		{"shift-right", "", func(r *r801Rig) { r.stroke(port.KeyRight, port.ModShift) }},
		{"select all", "package a", func(r *r801Rig) { r.s.driver().Chord('A', 0) }},
		// Changed (R84, front 2026-11-23: keys after a press off code do nothing to the code):
		// what types ends nothing there; after a press on code it is as before.
		{"typing", "", func(r *r801Rig) { r.heldThenInCode(func() { r.s.driver().Type("é") }) }},
		{"paste", "", func(r *r801Rig) { r.heldThenInCode(func() { r.w.Event(r.s.h, port.PasteEvent{Text: "pasted"}) }) }},
		{"delete", "", func(r *r801Rig) { r.heldThenInCode(func() { r.stroke(port.KeyDelete, 0) }) }},
		{"newline", "", func(r *r801Rig) { r.heldThenInCode(func() { r.stroke(port.KeyEnter, 0) }) }},
		{"next item", "", func(r *r801Rig) { r.w.Run(r.s.h, CmdItemNext) }},
		{"previous item", "", func(r *r801Rig) {
			r.goTo("b two")
			r.press(r.head(), 1)
			r.w.Run(r.s.h, CmdItemPrevious)
		}},
		{"go to", "var A", func(r *r801Rig) { r.goTo("var A") }},
		{"across to the next excerpt", "b ", func(r *r801Rig) {
			r.goTo("var A")
			r.press(r.head(), 1)
			from, _ := r.w.ReviewList().Focused()
			for range 12 {
				r.stroke(port.KeyDown, 0)
				r.frames()
				if id, _ := r.w.ReviewList().Focused(); id != from {
					return
				}
			}
			r.t.Fatal("premise: the arrow crossed into no other excerpt")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newR801(t)
			r.press(r.head(), 1)
			if !slices.Contains([]string{"typing", "paste", "delete", "newline"}, c.name) {
				r.refused("premise") // a caret key puts the caret after a refusal too; what types does not
			}
			c.do(r)
			r.commentsOn(c.name, c.quote)
		})
	}
}

func TestR801UndoPutsTheCaretInCode(t *testing.T) {
	r := newR801(t)
	r.s.driver().Type("typed")
	r.goTo("var A")
	r.press(r.head(), 1)
	r.s.driver().Chord('Z', 0) // goes to the change
	r.commentsOn("after undo went to its change", r801Code)
}

func TestR801DraftLineKeepsItsDraft(t *testing.T) {
	r := newR801(t)
	r.draft("why two?")
	id := r.w.TraySelected()
	r.press(r.head(), 1)
	r.refused("with a draft on the line")
	r.press(r.code, 1)
	r.cmdK()
	if r.w.comp == nil || r.w.comp.edit != id {
		t.Fatalf("R56a: cmd-K on the draft's line again did not open the draft: %+v %q", r.w.comp, r.w.Message())
	}
}

func TestR801TheCaretsOtherCommentKeys(t *testing.T) {
	for _, id := range []string{CmdCommentBox, CmdCommentEdit} {
		t.Run(id, func(t *testing.T) {
			r := newR801(t)
			r.draft("why two?")
			c := r.w.TraySelected()
			r.press(r.head(), 1)
			r.w.Run(r.s.h, id)
			if r.w.comp != nil || r.w.BoxOpen(c) {
				t.Fatalf("%s acted on the line the caret was left on", id)
			}
			for _, h := range r.w.Hints() {
				if strings.Contains(h, "open comment") {
					t.Fatalf("the key line offers %q", h)
				}
			}
		})
	}
}

func TestR801ItemKeysAfterAPressOffCode(t *testing.T) {
	for _, id := range []string{CmdMarkReviewed, CmdFoldItem} {
		r := newR801(t)
		was := r.w.Summary()
		r.press(r.head(), 1)
		r.w.Run(r.s.h, id)
		r.s.settle()
		if x := r.w.Summary(); x.Reviewed != was.Reviewed || len(r.w.rv.code.fold) != 0 {
			t.Fatalf("%s after a press on a head acted on the caret's item: %+v", id, x)
		}
		if !strings.Contains(r.w.Message(), "Cursor is not in a review item") {
			t.Fatalf("%s said %q", id, r.w.Message())
		}
	}
}

func TestR801FoldedHead(t *testing.T) {
	r := threeItems(t, -1)
	r.caret(0, false)
	r.mark(0) // folds it: the caret is on its head
	rc, ok := r.w.ReviewList().ItemRect(r.head(0))
	if !ok {
		t.Fatal("premise: the head is not painted")
	}
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: reviewPoint(r.w, port.Point{X: rc.Max.X - 4, Y: rc.Max.Y - 3}), Clicks: 1})
	r.frames()
	r.s.driver().Chord('K', 0)
	if r.w.comp != nil {
		t.Fatal("cmd-K after the press that opened a fold opened a box")
	}
}

func TestR801ArrowOffAFoldedHead(t *testing.T) {
	r := threeItems(t, -1)
	r.caret(1, false)
	p, ok := r.w.ReviewList().ActionPoint(r.head(1), reviewcomp.ActMark)
	if !ok {
		t.Fatal("premise: the mark control is not painted")
	}
	r.s.driver().Click(reviewPoint(r.w, p), 1) // marks and folds the caret's item: the caret is on its head
	r.frames()
	if id, _ := r.w.ReviewList().Focused(); id != 0 || !r.w.ReviewList().OffText {
		t.Fatal("premise: not on the folded head by a press off code")
	}
	r.s.driver().Key(port.KeyDown, 0) // off it, into code
	r.s.driver().Chord('K', 0)
	if r.w.comp == nil {
		t.Fatalf("an arrow into code did not end the refusal: %q", r.w.Message())
	}
}

func TestR801ArrowWithNoCaretYet(t *testing.T) {
	r := threeItems(t, -1)
	l := r.w.ReviewList()
	l.Unfocus(paneHost{r.s.h})
	r.w.dropAim()
	r.frames()
	rc, ok := l.ItemRect(r.head(0))
	if !ok {
		t.Fatal("premise: the head is not painted")
	}
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: reviewPoint(r.w, port.Point{X: rc.Min.X + 60, Y: rc.Max.Y - 3}), Clicks: 1})
	r.s.driver().Key(port.KeyDown, 0) // the first caret
	r.s.driver().Chord('K', 0)
	if r.w.comp == nil {
		t.Fatalf("the arrow that put a caret did not end the refusal: %q", r.w.Message())
	}
}

func TestR801Narrow(t *testing.T) {
	for _, width := range []float32{700, 420, 300} {
		r := newR801(t)
		r.s.size = port.Point{X: width, Y: 2600}
		r.frames()
		r.press(r.head(), 1)
		r.refused("narrow")
	}
}

func TestR801Unsaved(t *testing.T) {
	r := newR801(t)
	r.s.driver().Type("ünsaved 世")
	r.frames()
	if len(r.w.Dirty()) == 0 {
		t.Fatal("premise: saved")
	}
	r.code = r.caretPoint() // the head may have grown a row: "changed since loaded"
	r.press(r.head(), 1)
	r.refused("unsaved")
	r.press(r.code, 1)
	r.commentsOn("code again, unsaved", "ünsaved 世")
}

func (r *r801Rig) multibuffer() {
	r.t.Helper()
	if err := r.w.OpenMultibuffer(r.s.h, []string{"a.go:3-5", "b.txt:1-2"}); err != nil {
		r.t.Fatal(err)
	}
	r.s.settle()
	r.s.until("the multibuffer's caret", func() bool { ed, _ := r.w.mbCaret(); return ed != nil && !r.w.Busy() })
	r.frames()
}

func (r *r801Rig) mbHead() port.Point {
	r.t.Helper()
	p, ok := r.w.MultibufferHeadPoint(1)
	if !ok {
		r.t.Fatal("premise: no multibuffer head")
	}
	rev := r.w.reviewRect()
	return port.Point{X: rev.Min.X + rev.Dx()/2, Y: p.Y} // off path and right controls (piece 12)
}

func (r *r801Rig) offersComment() bool {
	return slices.ContainsFunc(r.w.Hints(), func(h string) bool { return strings.Contains(h, "comment on") })
}

func TestR801Multibuffer(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	code := r.caretPoint()
	if !r.offersComment() {
		t.Fatalf("premise: no comment hint: %q", r.w.Hints())
	}
	r.press(r.mbHead(), 1)
	r.frames()
	if r.offersComment() {
		t.Fatalf("the key line offers what cmd-K refuses: %q", r.w.Hints())
	}
	r.refused("a multibuffer's head")
	r.press(code, 1)
	r.frames()
	if !r.offersComment() {
		t.Fatalf("no comment hint on code again: %q", r.w.Hints())
	}
	r.commentsOn("a multibuffer's code", "")
}

func TestR801MultibufferControls(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	l, snap := r.w.paneList(), r.w.Multibuffer().Snapshot()
	var actions []port.Point
	for i := range snap.Len() {
		if it := snap.Item(i); it.Head != nil {
			for _, c := range it.Head.Cells {
				if p, ok := l.ActionPoint(it.ID, c.Action); ok && c.Action != "" {
					actions = append(actions, reviewPoint(r.w, p))
				}
			}
		}
	}
	if len(actions) == 0 {
		t.Fatal("premise: no controls")
	}
	for i := range actions {
		x := newR801(t)
		x.multibuffer()
		x.press(actions[i], 1)
		x.s.settle()
		if x.w.target() != paneRight {
			continue // it went to the file: cmd-K is the file's
		}
		x.refused("a multibuffer's control")
	}
}

func TestR801MultibufferDoubleClickEntersTheFile(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	p := r.mbHead()
	r.press(p, 1)
	r.refused("the first click")
	pathPt, ok := r.w.MultibufferHeadPoint(1)
	if !ok {
		t.Fatal("premise: no multibuffer head path")
	}
	r.press(pathPt, 1)
	r.s.settle()
	r.frames()
	if r.w.Focus() != "file" { // tabs-a: the file's tab, in the file side
		t.Fatal("premise: the path click entered no file")
	}
	r.commentsOn("in the file entered", "")
}

func TestR801MultibufferOpenedOverAPressedHead(t *testing.T) {
	r := newR801(t)
	r.press(r.head(), 1)
	r.multibuffer()
	r.commentsOn("a multibuffer just opened has its own caret", "")
	r.stroke(port.KeyEscape, 0)
	r.w.CloseMultibuffer(r.s.h)
	r.w.setFocus(r.s.h, paneRight)
	r.frames()
	r.refused("the code view again, its caret not put since")
}

func TestR801Closed(t *testing.T) {
	r := newR801(t)
	r.press(r.head(), 1)
	if err := r.l.Close(); err != nil {
		t.Fatal(err)
	}
	r.cmdK()
	if r.w.comp != nil {
		t.Fatal("a box after Close")
	}
}

// Attacks on the fix.

func TestR801EscThatOnlyDropsTheSelection(t *testing.T) {
	r := newR801(t)
	r.stroke(port.KeyRight, port.ModShift)
	r.frames()
	r.press(r.head(), 1)
	r.stroke(port.KeyEscape, 0) // the caret stays where it was left
	if r.w.target() != paneRight {
		t.Fatal("premise: esc left the pane")
	}
	r.refused("after esc dropped the selection")
}

func TestR801ModifiedPressInCode(t *testing.T) {
	for _, m := range []port.Mods{port.ModAlt, port.ModShift, port.ModCmd} {
		r := newR801(t)
		r.press(r.head(), 1)
		r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: r.code, Clicks: 1, Mods: m})
		r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: r.code, Mods: m})
		r.commentsOn("a press in code with a modifier", "")
	}
}

func TestR801CommentCellTapPutsNoCaret(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	code := r.caretPoint()
	r.press(r.mbHead(), 1)
	r.press(port.Point{X: r.w.reviewRect().Min.X + 3, Y: code.Y}, 1) // no hover: the tap only shows the +
	if r.w.comp != nil {
		r.stroke(port.KeyEscape, 0)
	}
	r.refused("after a tap that only showed the +")
}

func TestR801ButtonKeepsItsMeaning(t *testing.T) {
	for _, pressed := range []bool{false, true} { // whatever the press before
		r := newR801(t)
		r.multibuffer()
		code := r.caretPoint()
		if pressed {
			r.press(r.mbHead(), 1)
			r.frames()
		}
		r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerMove, Pos: code})
		r.frames()
		_, _, plus, _, ok := r.w.MultibufferCommentButton()
		if !ok {
			t.Fatal("premise: no + under the pointer")
		}
		r.press(plus, 1)
		if r.w.comp == nil {
			t.Fatalf("the + opened no box: %q", r.w.Message())
		}
		r.stroke(port.KeyEscape, 0)
		r.frames()
		if pressed {
			r.refused("the + put no caret: it ends nothing")
		} else {
			r.commentsOn("cmd-K after the +'s box, as before E1", "")
		}
	}
}

func TestR801MultibufferBackButton(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	head := r.mbHead()
	r.press(head, 1)
	r.w.mbEnterHere(r.s.h, r.w.listResults(), 0) // undo's way in place (tabs-a: the person's enter opens the file's tab)
	r.frames()
	// the file's lines above the excerpt come in above it and push its head
	// up past the top (piece 9: no edge row left room for them): scroll up
	r.w.Event(r.s.h, port.ScrollEvent{Pos: reviewPoint(r.w, port.Point{X: 100, Y: 100}), Delta: port.Point{Y: -400}})
	r.frames()
	l, snap := r.w.paneList(), r.w.Multibuffer().Snapshot()
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Head == nil {
			continue
		}
		for _, c := range it.Head.Cells {
			if c.Action != mbuf.ActBack {
				continue
			}
			p, ok := l.ActionPoint(it.ID, c.Action)
			if !ok {
				continue
			}
			r.press(reviewPoint(r.w, p), 1)
			r.frames()
			if r.w.listResults().m.Entered() != "" {
				t.Fatal("premise: back did not go back")
			}
			r.refused("after the back button")
			return
		}
	}
	t.Fatal("premise: no back button")
}

func TestR801NoteRow(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	r.write("b.txt", "")
	r.frames()
	p, ok := r.w.MultibufferNotePoint("")
	if !ok {
		t.Fatalf("premise: no note row:\n%s", r.w.MultibufferDump())
	}
	r.press(p, 1)
	r.refused("a note row")
}

func TestR801AKeyThatTypedNothingEndsNothing(t *testing.T) {
	r := newR801(t)
	r.goTo("package a")
	r.stroke(port.KeyUp, port.ModCmd)
	r.frames()
	r.press(r.head(), 1)
	r.stroke(port.KeyBackspace, 0) // nothing before the caret
	r.refused("a key that could delete nothing")
}

// Every press in the pane either put the caret on the line under it, and
// cmd-K comments on that line, or cmd-K refuses.
func TestR801SweepOfThePane(t *testing.T) {
	for _, mb := range []bool{false, true} {
		for _, width := range []float32{1100, 420} {
			r := newR801(t)
			r.s.size.X = width
			if width < 1000 {
				r.s.size.Y = 2000
			}
			r.frames()
			r.draft("why two?")
			if v, ok := r.w.cfg.Book.Get(r.w.TraySelected()); ok {
				r.w.toggleBoxOf(v.ID) // open, so that the sweep crosses a box
			}
			if mb {
				r.multibuffer()
			}
			r.frames()
			area := r.w.reviewRect()
			refused, onCode := 0, 0
			for y := area.Min.Y + 1; y < area.Max.Y; y += 7 {
				for _, x := range []float32{r.w.th.Space.Unit + 1, 12, 60, area.Dx() - 3} { // left of Unit is the divider's
					p := port.Point{X: area.Min.X + x, Y: y}
					l := r.w.paneList()
					if l == nil {
						t.Fatal("premise: no list")
					}
					action := false
					snap := l.Painted()
					for i := range snap.Len() {
						it := snap.Item(i)
						if it.Head == nil {
							continue
						}
						if rc, ok := l.ItemRect(it.ID); ok && y >= area.Min.Y+rc.Min.Y && y < area.Min.Y+rc.Max.Y {
							action = slices.ContainsFunc(it.Head.Cells, func(c view.HeadCell) bool { return c.Action != "" })
						}
					}
					if action && x != 60 {
						continue // its buttons are pressed one by one above
					}
					id, ed, lp, onText := l.TextAt(port.Point{X: p.X - area.Min.X, Y: p.Y - area.Min.Y})
					want := -1
					if onText {
						if off, ok := ed.OffsetAt(lp); ok {
							want = ed.TextView().Text.OffsetToPoint(off).Line
						}
					}
					wasOff := l.OffText
					wasID, wasEd := l.Focused()
					var wasHead int
					codePart := false // a +, a mark or a box of a line: code, and no caret moves
					if onText {
						_, gutter := ed.GutterAt(lp)
						box, _, inBox := ed.BoxAt(lp)
						_, _, removed := ed.BlockRowAt(lp)
						codePart = (gutter || inBox) && !removed && !strings.HasPrefix(box, "b:")
					}
					if wasEd != nil {
						wasHead = wasEd.Selections().Main().Head
					}
					r.press(p, 1)
					if r.w.comp != nil { // the press's own box: a draft's, a removed row's
						r.stroke(port.KeyEscape, 0)
						r.w.setFocus(r.s.h, paneRight)
						r.frames()
						continue
					}
					if r.w.target() != paneRight {
						r.w.setFocus(r.s.h, paneRight)
						r.frames()
						continue
					}
					r.cmdK()
					if c := r.w.comp; c != nil {
						fid, fe := l.Focused()
						asItWas := codePart && !wasOff && (fid != wasID || fe.Selections().Main().Head == wasHead)
						if !onText || !asItWas && (fid != id || fe.TextView().Text.OffsetToPoint(fe.Selections().Main().Head).Line != want) {
							t.Fatalf("mb %v, width %v, press at %v (on text %v): cmd-K opened a box on %q, not on what was pressed", mb, width, p, onText, c.sel.Quote)
						}
						r.stroke(port.KeyEscape, 0)
						r.w.setFocus(r.s.h, paneRight)
						onCode++
					} else {
						refused++
					}
					r.frames()
					if l != r.w.paneList() || l.Painted().Len() == 0 {
						t.Fatal("premise: the pane changed under the sweep")
					}
				}
			}
			if refused == 0 || onCode == 0 {
				t.Fatalf("premise: mb %v, width %v: %d refused, %d on code", mb, width, refused, onCode)
			}
		}
	}
}

func TestR801InputMethod(t *testing.T) {
	r := newR801(t)
	ti := r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "k")
	ti.SetMarkedRange(a, a+1) // composing
	r.frames()
	r.press(r.head(), 1)
	ti.SetMarkedRange(-1, -1) // the platform closes it: no typing
	if !r.w.ReviewList().OffText {
		t.Fatal("a composition closed put the caret in code")
	}
	// Changed (R84, front 2026-11-23: keys after a press off code do nothing to the code):
	// committed text ends the hold only in code.
	r.heldThenInCode(func() {
		a, b := ti.Selection()
		ti.ReplaceText(a, b, "世")
	})
	r.commentsOn("typed by the input method", "世")
}

func TestR801KeyThatEntersTheFileWhole(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	r.press(r.mbHead(), 1)
	r.w.Run(r.s.h, CmdMbEnter) // a jump that puts the caret
	r.frames()
	if r.w.Focus() != "file" { // tabs-a: the file's tab
		t.Fatal("premise: no file entered")
	}
	r.commentsOn("in the file the key entered", "")
}

// The state is of the pane: a multibuffer that closes after a press on its
// head does not uncover the code view's old caret.
func TestR801MultibufferClosedAfterAPressOnItsHead(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	r.press(r.mbHead(), 1)
	r.w.CloseMultibuffer(r.s.h)
	r.w.setFocus(r.s.h, paneRight)
	r.frames()
	r.refused("the multibuffer closed")
	r.press(r.code, 1)
	r.commentsOn("code in the code view again", r801Code)
}

func TestR801MultibufferOverAnotherGoesBack(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	under := r.w.listResults()
	xs := slices.Clone(under.xs)
	if err := r.w.openResults(r.s.h, byLookup, "over", xs, true); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	r.s.until("the caret of the one over", func() bool { ed, _ := r.w.mbCaret(); return ed != nil })
	r.frames()
	r.press(r.mbHead(), 1)
	r.w.closeResults(r.s.h, r.w.sides[paneRight].cur, false)
	r.w.setFocus(r.s.h, paneRight)
	r.frames()
	if r.w.listResults() != under {
		t.Fatal("premise: not back to the one under")
	}
	r.refused("back in the multibuffer under")
}

func TestR801CommittedTextEndsIt(t *testing.T) {
	r := newR801(t)
	ti := r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "k")
	ti.SetMarkedRange(a, a+1) // composing
	r.frames()
	r.press(r.head(), 1)
	// Changed (R84, front 2026-11-23: keys after a press off code do nothing to the code):
	// the commit changes nothing; committed in code it is as before.
	_, ed := r.w.ReviewList().Focused()
	before := ed.Text()
	ti.ReplaceText(a, a+1, "世") // the input method's own edit, no command
	if ed.Text() != before {
		t.Fatalf("committed off code: %q", r.w.Message())
	}
	r.refused("committed off code")
	r.press(r.code, 1)
	r.frames()
	a, b = ti.Selection()
	ti.ReplaceText(a, b, "世")
	r.commentsOn("text committed at the caret", "世")
}

func TestR801MultibufferOpenedAgainOnOtherLines(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	r.press(r.mbHead(), 1)
	if err := r.w.OpenMultibuffer(r.s.h, []string{"b.txt:1-2"}); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	r.frames()
	r.commentsOn("the new list's caret was put on its first excerpt", "b ")
}

func TestR801CaretTheListPutByItself(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	r.press(r.mbHead(), 1)
	l := r.w.paneList()
	l.Unfocus(paneHost{r.s.h})
	r.frames() // KeepCaret gives it one
	if _, ed := l.Focused(); ed == nil {
		t.Fatal("premise: the list put no caret")
	}
	r.refused("a caret the list put by itself")
}

func TestR801ButtonAfterALostRelease(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	code := r.caretPoint()
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: code, Clicks: 1}) // its release never comes
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: r.mbHead(), Clicks: 1})
	r.frames()
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerMove, Pos: code})
	r.frames()
	_, _, plus, _, ok := r.w.MultibufferCommentButton()
	if !ok {
		t.Fatal("premise: no +")
	}
	r.press(plus, 1)
	if r.w.comp != nil {
		r.stroke(port.KeyEscape, 0)
	}
	r.frames()
	r.refused("the + after a release that never came")
}

// ---- the fix round after rev12e1

var r801Keys = []struct {
	id   string
	spec string
}{{CmdComment, "cmd-K"}, {CmdCommentBox, "ctrl-alt-K"}, {CmdCommentEdit, "ctrl-alt-shift-K"}, {CmdMarkReviewed, "ctrl-alt-E"}}

type r801State struct {
	texts    map[string]string
	reviewed int
}

func (r *r801Rig) stateNow() r801State {
	s := r801State{texts: map[string]string{}}
	for name, t := range r.w.tabs {
		s.texts[name] = t.doc.Buf.Snapshot().Text().String()
	}
	p := r.w.Summary()
	s.reviewed = p.Reviewed
	return s
}

// Each non-code press, each key, then each way words are typed: a refused
// comment key's words are in no file; cmd-E marks nothing and changes nothing
// about typing.
func TestR801AttackOffCodeThenKeyThenWords(t *testing.T) {
	presses := slices.Clone(r801Presses)
	presses = append(presses,
		struct {
			name string
			at   func(r *r801Rig) port.Point
		}{"inside edge", func(r *r801Rig) port.Point {
			return port.Point{X: r.w.reviewRect().Min.X + 1, Y: r.w.reviewRect().Max.Y - 3}
		}},
		struct {
			name string
			at   func(r *r801Rig) port.Point
		}{"removed row", (*r801Rig).removed},
		struct {
			name string
			at   func(r *r801Rig) port.Point
		}{"multibuffer head", func(r *r801Rig) port.Point {
			r.multibuffer()
			return r.mbHead()
		}})
	words := []struct {
		name string
		do   func(r *r801Rig)
	}{
		{"typed", func(r *r801Rig) { r.s.driver().Type("why this?") }},
		{"typed a letter at a time", func(r *r801Rig) {
			for _, c := range "why this?" {
				r.s.driver().Type(string(c))
				r.frames()
			}
		}},
		{"pasted", func(r *r801Rig) { r.w.Event(r.s.h, port.PasteEvent{Text: "why this?"}) }},
		{"composed", func(r *r801Rig) {
			ti := r.w.TextInput()
			a, b := ti.Selection()
			ti.ReplaceText(a, b, "w")
			ti.SetMarkedRange(a, a+1)
			ti.ReplaceText(a, a+1, "世")
			ti.SetMarkedRange(-1, -1)
		}},
		{"enter, backspace, delete, tab", func(r *r801Rig) {
			for _, k := range []port.Key{port.KeyEnter, port.KeyBackspace, port.KeyDelete, port.KeyTab} {
				r.stroke(k, 0)
			}
		}},
		{"a frame, the window away and back", func(r *r801Rig) {
			r.frames()
			r.w.Event(r.s.h, port.FocusEvent{Focused: false})
			r.frames()
			r.w.Event(r.s.h, port.FocusEvent{Focused: true})
			r.frames()
			r.s.driver().Type("why this?")
		}},
		{"after a reload", func(r *r801Rig) {
			r.reload()
			r.s.driver().Type("why this?")
		}},
	}
	skip := func(key, word string) bool { return key == CmdMarkReviewed && word != "typed" }
	// Under -short, a pairwise set of press x key x words; the full product
	// runs without -short.
	// Audit (-short, counted 2026-12-07; the full product reaches the same): a
	// removed row's box left (removed row/comment.add/a frame, the window away
	// and back); cmd-E with the caret landed (More/review.markReviewed/typed)
	// and not (mark/review.markReviewed/typed); the key's "click a code line
	// first" (More/comment.add/composed) and the folded head's message
	// (mark/comment.add/a frame, the window away and back); the words checked
	// in a.go and b.txt (More/comment.add/composed).
	var keep func(...int) bool // nil at full size: every cell runs
	if testing.Short() {
		keep = pairwise.Keep([]int{len(presses), len(r801Keys), len(words)}, func(i []int) bool { return !skip(r801Keys[i[1]].id, words[i[2]].name) })
	}
	for pi, p := range presses {
		for ki, k := range r801Keys {
			for wi, w := range words {
				if keep != nil && !keep(pi, ki, wi) {
					continue
				}
				if skip(k.id, w.name) {
					continue // cmd-E changes nothing about typing
				}
				t.Run(p.name+"/"+k.id+"/"+w.name, func(t *testing.T) {
					r := newR801(t)
					at := p.at(r)
					r.press(at, 1)
					if r.w.comp != nil {
						r.stroke(port.KeyEscape, 0) // a removed row's box, left
					}
					r.s.settle()
					before := r.stateNow()
					landed, _ := r.w.paneList().Focused()
					r.s.driver().Press(k.spec)
					if r.w.comp != nil {
						t.Fatalf("a box opened on %q", r.w.comp.sel.Quote)
					}
					if k.id == CmdMarkReviewed {
						if now := r.stateNow(); landed != 0 && now.reviewed != before.reviewed {
							t.Fatalf("cmd-E marked the item the caret was left in: %+v", now)
						}
						return
					}
					if !strings.HasSuffix(r.w.Message(), "click a code line first") && !(r.w.caretOnFoldedHead() && r.w.Message() == r.w.foldedNoComment()) {
						t.Fatalf("the key said %q", r.w.Message())
					}
					w.do(r)
					for name, text := range r.stateNow().texts {
						if was, ok := before.texts[name]; ok && text != was {
							t.Fatalf("the words are in %s: %q", name, text)
						}
					}
				})
			}
		}
	}
}

// Each press on code, each key, then typing: all as before E1.
func TestR801AttackCodePressThenKeyThenWords(t *testing.T) {
	for _, mb := range []bool{false, true} {
		for _, what := range []string{"text", "line number", "mark", "box"} {
			for _, k := range r801Keys {
				if mb && k.id == CmdMarkReviewed {
					continue // a multibuffer has no marks
				}
				r := newR801(t)
				r.draft("why two?")
				id := r.w.TraySelected()
				if mb {
					r.multibuffer()
				}
				code := r.caretPoint()
				r.press(code, 1)
				r.frames()
				at := code
				switch what {
				case "line number":
					at.X = r.w.reviewRect().Min.X + 30
				case "mark", "box":
					var ok bool
					if mb {
						for _, m := range r.w.MultibufferMarks() {
							if m.ID == id {
								at, ok = m.At, true
							}
						}
					} else {
						at, ok = r.w.CodeMarkOf(id)
					}
					if !ok {
						t.Fatal("premise: no mark")
					}
					if what == "box" {
						r.press(at, 1)
						r.frames()
						l := r.w.paneList()
						fid, _ := l.Focused()
						vt, _ := l.TextOrigin(fid)
						found := false
						for _, h := range r.w.box.hits {
							if h.pane == paneRight {
								at, found = reviewPoint(r.w, port.Point{X: h.r.Min.X - 2, Y: vt + (h.r.Min.Y+h.r.Max.Y)/2}), true
							}
						}
						if !found {
							t.Fatal("premise: no box")
						}
					}
				}
				r.press(at, 1)
				r.frames()
				if r.w.paneList().OffText {
					t.Fatalf("mb %v, %s: a press on code set the refusal", mb, what)
				}
				before := r.w.Summary()
				open := r.w.BoxOpen(id)
				r.s.driver().Press(k.spec)
				switch k.id {
				case CmdComment, CmdCommentEdit:
					if r.w.comp == nil || r.w.comp.edit != id {
						t.Fatalf("mb %v, %s, %s: the line's draft did not open: %q", mb, what, k.id, r.w.Message())
					}
					r.s.driver().Type(" typed")
					if !strings.Contains(r.w.comp.ed.Text(), "typed") {
						t.Fatalf("mb %v, %s, %s: the words are not in the box", mb, what, k.id)
					}
				case CmdCommentBox:
					if r.w.BoxOpen(id) == open {
						t.Fatalf("mb %v, %s: cmd-shift-K did nothing: %q", mb, what, r.w.Message())
					}
					r.s.driver().Type("typed")
					if strings.Contains(r.w.Message(), "not typed") {
						t.Fatalf("mb %v, %s: typing refused", mb, what)
					}
				default:
					r.s.settle()
					if x := r.w.Summary(); x.Reviewed != before.Reviewed+1 {
						t.Fatalf("%s: cmd-E did not mark the caret's item: %q", what, r.w.Message())
					}
				}
			}
		}
	}
}

// What a refusal must leave as it is, and when it ends.
func TestR801WhatARefusalLeaves(t *testing.T) {
	for _, mb := range []bool{false, true} {
		r := newR801(t)
		if mb {
			r.multibuffer()
		}
		code := r.caretPoint()
		r.s.driver().Type("TYPED")
		r.stroke(port.KeyRight, port.ModShift)
		r.frames()
		_, ed := r.w.paneList().Focused()
		sel := ed.Selections().Main()
		if sel.Empty() {
			t.Fatal("premise: no selection")
		}
		head := func() port.Point {
			if mb {
				return r.mbHead()
			}
			return r.head()
		}
		r.press(head(), 1)
		r.refused("premise")
		if ed.Selections().Main() != sel {
			t.Fatalf("mb %v: the refusal took the selection", mb)
		}
		r.s.h.clip = ""
		r.s.driver().Chord('C', 0)
		if r.s.h.clip == "" {
			t.Fatalf("mb %v: cmd-C copies nothing after a refusal", mb)
		}
		r.s.driver().Chord('S', 0)
		r.s.settle()
		if len(r.w.Dirty()) != 0 {
			t.Fatalf("mb %v: cmd-S does not save after a refusal: %q", mb, r.w.Message())
		}
		r.s.driver().Chord('Z', 0)
		if strings.Contains(ed.Text(), "TYPED") {
			t.Fatalf("mb %v: undo is dead after a refusal: %q", mb, r.w.Message())
		}
		r.frames()
		r.press(head(), 1)
		r.refused("again")
		r.s.driver().Type("X")
		if !strings.HasSuffix(strings.ToLower(r.w.Message()), "click a code line first") || strings.Contains(ed.Text(), "X") {
			t.Fatalf("mb %v: typed after a refusal: %q", mb, r.w.Message())
		}
		r.press(code, 1) // the next press
		r.s.driver().Type("Y")
		if _, e := r.w.paneList().Focused(); !strings.Contains(e.Text(), "Y") {
			t.Fatalf("mb %v: typing dead after the next press: %q", mb, r.w.Message())
		}
	}
}

func TestR801ButtonAloneLeavesTyping(t *testing.T) {
	for _, p := range r801Presses {
		r := newR801(t)
		_, ed := r.w.ReviewList().Focused()
		r.press(p.at(r), 1)
		if id, _ := r.w.ReviewList().Focused(); id == 0 {
			continue // it folded the caret's item: no caret
		}
		// Changed (R84, front 2026-11-23: keys after a press off code do nothing to the code)
		r.s.driver().Type("typed")
		if strings.Contains(ed.Text(), "typed") {
			t.Fatalf("%s: a press alone left typing on: %q", p.name, r.w.Message())
		}
		r.stroke(port.KeyRight, 0) // a caret key ends it
		r.frames()
		_, ed = r.w.ReviewList().Focused()
		r.s.driver().Type("typed")
		if !strings.Contains(ed.Text(), "typed") {
			t.Fatalf("%s: a caret key did not end it: %q", p.name, r.w.Message())
		}
	}
}

func TestR801TheTypedWordsRefusalIsPainted(t *testing.T) {
	for _, width := range []float32{1920, 1600, 1280, 900, 700} {
		r := newR801(t)
		r.s.size.X = width
		r.frames()
		r.press(r.head(), 1)
		r.cmdK()
		r.s.driver().Type("why")
		r.s.c.keep = true
		r.s.frame()
		if !slices.ContainsFunc(r.s.c.texts, func(s string) bool {
			return strings.Contains(strings.ToLower(s), "click") && strings.Contains(s, "code line")
		}) {
			t.Fatalf("%v wide: nothing painted of %q", width, r.w.Message())
		}
	}
}

func TestR801RefusalOutlivesTheMultibuffer(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	r.press(r.mbHead(), 1)
	r.refused("in the multibuffer")
	r.w.CloseMultibuffer(r.s.h)
	r.w.setFocus(r.s.h, paneRight)
	r.frames()
	_, ed := r.w.ReviewList().Focused()
	was := ed.Text()
	r.s.driver().Type("why this?")
	if ed.Text() != was {
		t.Fatal("the words are in the code under the multibuffer that closed")
	}
}

func TestR801RefusalOutlivesTheMultibufferOver(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	_, under := r.w.paneList().Focused()
	was := under.Text()
	if err := r.w.openResults(r.s.h, byLookup, "over", slices.Clone(r.w.listResults().xs), true); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	r.s.until("the caret of the one over", func() bool { ed, _ := r.w.mbCaret(); return ed != nil })
	r.frames()
	r.press(r.mbHead(), 1)
	r.refused("in the one over")
	r.w.closeResults(r.s.h, r.w.sides[paneRight].cur, false)
	r.w.setFocus(r.s.h, paneRight)
	r.frames()
	r.s.driver().Type("why this?")
	if under.Text() != was {
		t.Fatal("the words are in the multibuffer under")
	}
}

// "Until the next press": also one that is not code, after which typing is
// what a press alone leaves it.
func TestR801TheNextPressEndsTheHold(t *testing.T) {
	for _, p := range r801Presses {
		if p.name != "item head" && p.name != "pane title" && p.name != "lane strip" {
			continue
		}
		r := newR801(t)
		_, ed := r.w.ReviewList().Focused()
		r.press(r.head(), 1)
		r.refused("premise")
		r.press(p.at(r), 1)
		// Changed (R84, front 2026-11-23: keys after a press off code do nothing to the code):
		// the next press ends the hold only on code.
		r.s.driver().Type("typed")
		if strings.Contains(ed.Text(), "typed") {
			t.Fatalf("%s: typing on after the next press off code: %q", p.name, r.w.Message())
		}
		r.goTo(r801Code)
		r.frames()
		r.press(r.caretPoint(), 1)
		_, ed = r.w.ReviewList().Focused()
		r.s.driver().Type("typed")
		if !strings.Contains(ed.Text(), "typed") {
			t.Fatalf("%s: typing still held after a press on code: %q", p.name, r.w.Message())
		}
	}
}

func TestR801BoxOfARemovedLine(t *testing.T) {
	r := newR801(t)
	r.press(r.removed(), 1)
	r.s.driver().Type("why was it removed?")
	r.stroke(port.KeyEnter, 0)
	r.frames()
	id := r.w.TraySelected()
	if !r.w.toggleBaseBox(id) {
		t.Fatal("premise: no comment on the removed line")
	}
	r.goTo("var A") // the caret put: the state ended
	l := r.w.ReviewList()
	var at port.Point
	found := false
	for _, v := range l.Visible() {
		vt, ok := l.TextOrigin(v)
		if !ok {
			continue
		}
		for _, h := range r.w.box.hits {
			if h.pane == paneRight && h.id == id && h.item == v {
				at, found = reviewPoint(r.w, port.Point{X: (h.r.Min.X + h.r.Max.X) / 2, Y: vt + (h.r.Min.Y+h.r.Max.Y)/2}), true
			}
		}
	}
	if !found {
		t.Fatal("premise: its box is not painted")
	}
	r.press(at, 1)
	r.refused("the box of a comment on a removed line")
}

func TestR801ShiftPressBesideABoxsPartsPutsNoCaret(t *testing.T) {
	r := newR801(t)
	r.draft("why two?")
	mark, ok := r.w.CodeMarkOf(r.w.TraySelected())
	if !ok {
		t.Fatal("premise: no mark")
	}
	r.press(mark, 1)
	r.frames()
	var box port.Rect
	for _, h := range r.w.box.hits {
		if h.pane == paneRight {
			box = h.r
		}
	}
	fe, _ := r.w.ReviewList().Focused()
	vt, _ := r.w.ReviewList().TextOrigin(fe)
	r.press(r.head(), 1)
	at := reviewPoint(r.w, port.Point{X: box.Min.X - 2, Y: vt + (box.Min.Y+box.Max.Y)/2})
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1, Mods: port.ModShift})
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at, Mods: port.ModShift})
	r.refused("a shift-press beside a box's parts puts no caret")
}

// Changed (R84, front 2026-11-23: keys after a press off code do nothing to the code):
// held, do edits nothing and cmd-K refuses; a press on code ends it, and do
// edits as before.
func (r *r801Rig) heldThenInCode(do func()) {
	r.t.Helper()
	_, ed := r.w.ReviewList().Focused()
	before := ed.Text()
	do()
	if ed.Text() != before {
		r.t.Fatalf("edited off code: %q", r.w.Message())
	}
	r.refused("held")
	r.press(r.code, 1)
	r.frames()
	do()
	if ed.Text() == before {
		r.t.Fatalf("still held in code: %q", r.w.Message())
	}
}
