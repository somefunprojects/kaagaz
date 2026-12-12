package ui

// The right-click menu on the review pane, results and tours (menu.go,
// front ruling 2026-12-12): a secondary press on code opens the file
// menu's rows for the pressed place; any other secondary press does
// nothing at all, its release with it.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// menuAsking makes w's lookups say what they were asked on ch, answering none.
func menuAsking(w *Workspace) chan DefRequest {
	ch := make(chan DefRequest, 8)
	w.SetDef(func(_ context.Context, q DefRequest) (wire.LookupResult, error) {
		ch <- q
		return wire.LookupResult{}, errors.New("not answered in this test")
	})
	return ch
}

func meAskedOn(t *testing.T, s *surface, ch chan DefRequest) DefRequest {
	t.Helper()
	var q DefRequest
	s.until("the lookup", func() bool {
		select {
		case q = <-ch:
			return true
		default:
			return false
		}
	})
	return q
}

// meMenuOf is the open menu's rows, "title key" each; nil when closed.
func meMenuOf(w *Workspace) []string {
	if !w.dropdown.isMenu() {
		return nil
	}
	var out []string
	for _, row := range w.dropdown.rows {
		out = append(out, strings.TrimSpace(row.text+" "+row.key))
	}
	return out
}

// meRowOf is a menu row as menuOf says it, its key from the live keymap.
func meRowOf(w *Workspace, title, id string) string {
	k := w.keyHint(id)
	if s, ok := w.textKey(id); ok && !w.reservedKey(s) {
		k = KeyString(s)
	}
	return strings.TrimSpace(title + " " + k)
}

func meLookRowsOf(w *Workspace, impl bool) []string {
	rows := []string{meRowOf(w, "Go to definition", CmdDefinition), meRowOf(w, "Find references", CmdReferences)}
	if impl {
		rows = append(rows, meRowOf(w, "Find implementations", CmdImplementations))
	}
	return rows
}

// mePressRow presses and releases the middle of the painted menu row title.
func mePressRow(t *testing.T, s *surface, title string) {
	t.Helper()
	w, i := s.w, slices.IndexFunc(s.w.dropdown.rows, func(r dirRow) bool { return r.text == title })
	if !w.dropdown.isMenu() || i < 0 {
		t.Fatalf("no row %q in %q", title, meMenuOf(w))
	}
	rr := w.lay.dropRows
	s.click(port.Point{X: rr.Min.X + 4, Y: rr.Min.Y + (float32(i)+0.5)*w.th.Space.NoticeRow}, 1)
	s.frame()
}

func meRclick(s *surface, p port.Point, m port.Mods) {
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: m, Clicks: 1, Button: port.ButtonSecondary})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: m, Button: port.ButtonSecondary})
	s.frame()
}

// meCodeAt puts l's caret before name's second letter in the first painted
// text item showing name and says where that is in the window (body: l's
// side), the item, its editor and the offset.
func meCodeAt(t *testing.T, s *surface, l *view.List, body port.Rect, name string) (port.Point, view.ItemID, *view.Editor, int) {
	t.Helper()
	for _, pi := range l.PaintedItems() {
		ed := l.EditorOf(pi.ID)
		if pi.Head || ed == nil {
			continue
		}
		_, lines := ed.PaintedRows()
		tv := ed.TextView()
		for _, pl := range lines {
			a := tv.Text.LineStart(pl.Line)
			i := strings.Index(tv.Text.Slice(a, tv.Text.LineEnd(pl.Line)).String(), name)
			if i < 0 || pl.R0 != 0 {
				continue
			}
			l.FocusItem(s.h, pi.ID)
			ed.SelectRange(s.h, a+i+1, a+i+1)
			s.frame()
			vt, ok1 := l.TextOrigin(pi.ID)
			g, ok2 := ed.CaretGeom()
			if !ok1 || !ok2 {
				t.Fatalf("premise: %q not painted", name)
			}
			return port.Point{X: body.Min.X + g.X + 1, Y: body.Min.Y + vt + g.Baseline - 2}, pi.ID, ed, a + i + 1
		}
	}
	t.Fatalf("premise: no painted line with %q", name)
	return port.Point{}, 0, nil, 0
}

// everything a press could change, as the next frame shows it
func mePressState(s *surface, l *view.List) string {
	s.frame()
	w := s.w
	var b strings.Builder
	fmt.Fprintf(&b, "keys %v target %v comp %v inp %v drop %v held %v msg %q split %v\n", w.kside, w.target(), w.comp != nil, w.inp != nil, w.dropdown.open(), w.menuPressHeld, w.Message(), w.split)
	for p := range w.sides {
		if v := w.sides[p].cur; v != nil {
			fmt.Fprintf(&b, "side %d kind %v %p\n", p, v.kind, v)
		}
	}
	if w.cur != nil && w.cur.ed != nil {
		fmt.Fprintf(&b, "file %s %v %v\n", w.cur.path, w.cur.ed.Selections().Ranges(), w.cur.ed.ScrollY())
	}
	if l != nil {
		id, ed := l.Focused()
		fmt.Fprintf(&b, "item %d off %v\n", id, l.OffText)
		if ed != nil {
			fmt.Fprintf(&b, "sel %v\n", ed.Selections().Ranges())
		}
	}
	if w.comp != nil {
		b.WriteString("box " + w.comp.ed.Text() + "\n")
	}
	if w.inp != nil {
		b.WriteString("input " + w.inp.ed.Text() + "\n")
	}
	b.WriteString(strings.Join(s.c.texts, "|"))
	return b.String()
}

// A review of two edits, its lookups asked on asked.
func meMenuReview(t *testing.T) (*surface, *view.List, port.Rect, chan DefRequest) {
	t.Helper()
	l, s := twoLaneSurface(t)
	t.Cleanup(func() { l.Close() })
	asked := menuAsking(l.W)
	s.frame()
	return s, l.W.ReviewList(), l.W.bodyOf(l.W.whereIs(l.W.reviewTab())), asked
}

// P2, P3: a name in the review's code, the keys on another item: the
// rows the file menu gives a name in Go, and "Go to definition" asks what
// cmd-click on the same pixel asks.
func TestMenuEverywhereReviewLookupIsCmdClick(t *testing.T) {
	s, l, body, asked := meMenuReview(t)
	w := s.w
	p, item, ed, off := meCodeAt(t, s, l, body, "Zero()")
	meCodeAt(t, s, l, body, "Edited") // the keys on the other item
	if id, _ := l.Focused(); id == item {
		t.Fatal("premise: one item")
	}
	meRclick(s, p, 0)
	want := append(meLookRowsOf(w, true), meRowOf(w, "Open Old Version", CmdOpenOld), meRowOf(w, "Paste", menuPaste)) // the excerpt is the file's: it takes typing
	if got := meMenuOf(w); !slices.Equal(got, want) {
		t.Fatalf("menu %q, want %q", got, want)
	}
	if id, fe := l.Focused(); id != item || fe != ed || ed.Selections().Main().Head != off || !ed.Selections().Main().Empty() {
		t.Fatalf("the keys on item %d (%v), want the pressed %d at %d", id, ed.Selections().Ranges(), item, off)
	}
	if b := w.lay.dropR; b.Min != p {
		t.Fatalf("menu at %v, pressed at %v", b.Min, p)
	}
	mePressRow(t, s, "Go to definition")
	got := meAskedOn(t, s, asked)
	if got.Name != "Zero" {
		t.Fatalf("asked %+v", got)
	}
	s.settle()
	meCodeAt(t, s, l, body, "Edited")
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCmd, Clicks: 1})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: port.ModCmd})
	s.frame()
	if cmd := meAskedOn(t, s, asked); cmd != got {
		t.Fatalf("menu asked %+v, cmd-click %+v", got, cmd)
	}
}

// P2: in a comment, a name has its definition row only; past the end of
// a line, none; with a selection, comment and copy as their keys do them.
func TestMenuEverywhereReviewRowsAtThePlace(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w
	p, _, _, _ := meCodeAt(t, s, l, body, "Edited")
	meRclick(s, p, 0)
	if want := []string{meRowOf(w, "Go to definition", CmdDefinition), meRowOf(w, "Open Old Version", CmdOpenOld), meRowOf(w, "Paste", menuPaste)}; !slices.Equal(meMenuOf(w), want) {
		t.Fatalf("in a comment: %q, want %q", meMenuOf(w), want)
	}
	s.press(port.KeyEscape, 0)
	p.X = body.Max.X - body.Dx()/4 // past the line's end
	meRclick(s, p, 0)
	if want := []string{meRowOf(w, "Open Old Version", CmdOpenOld), meRowOf(w, "Paste", menuPaste)}; !slices.Equal(meMenuOf(w), want) {
		t.Fatalf("past the end: %q, want %q", meMenuOf(w), want)
	}
	s.press(port.KeyEscape, 0)

	// a selection: inside it, it stays; Copy copies what the copy key does
	p, _, ed, off := meCodeAt(t, s, l, body, "Zero()")
	ed.SelectRange(s.h, off-1, off+3)
	s.frame()
	meRclick(s, p, 0)
	want := append(meLookRowsOf(w, true), meRowOf(w, "Open Old Version", CmdOpenOld), meRowOf(w, "Comment on selection", CmdComment), meRowOf(w, "Copy", menuCopy), meRowOf(w, "Paste", menuPaste))
	if got := meMenuOf(w); !slices.Equal(got, want) {
		t.Fatalf("menu %q, want %q", got, want)
	}
	mePressRow(t, s, "Copy")
	if s.h.clip != "Zero" {
		t.Fatalf("copied %q", s.h.clip)
	}
	s.h.clip = ""
	k, _ := w.textKey(menuCopy)
	w.Event(s.h, k)
	if s.h.clip != "Zero" {
		t.Fatalf("the copy key copied %q", s.h.clip)
	}
	// Comment on selection opens the box the comment key opens
	meRclick(s, p, 0)
	mePressRow(t, s, "Comment on selection")
	byMenu := composed(w)
	if w.comp == nil {
		t.Fatalf("no box: %s", byMenu)
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	ed.SelectRange(s.h, off-1, off+3)
	s.frame()
	w.Run(s.h, CmdComment)
	s.frame()
	if byKey := composed(w); byKey != byMenu {
		t.Fatalf("menu %q, key %q", byMenu, byKey)
	}
}

// P1: a secondary press on anything in the review but code does nothing,
// its release neither, and the next primary press acts as ever.
func TestMenuEverywhereNothingElseInTheReview(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w
	headY := func() float32 {
		for _, pi := range l.PaintedItems() {
			if r, ok := l.ItemRect(pi.ID); ok && pi.Head {
				return body.Min.Y + (r.Min.Y+r.Max.Y)/2
			}
		}
		t.Fatal("premise: no head painted")
		return 0
	}
	act := func(n int, a string) func() port.Point {
		return func() port.Point {
			p, ok := w.CodeActionPoint(n, a)
			if !ok {
				t.Fatalf("premise: no %s on head %d", a, n)
			}
			return p
		}
	}
	cases := []struct {
		name string
		at   func() port.Point
	}{
		{"a head row", func() port.Point { return port.Point{X: body.Max.X - 40, Y: headY()} }},
		{"a fold control", act(1, "fold")},
		{"a tick box", act(1, "mark")},
		{"the file head's tick", act(1, "markFile")},
		{"the lane strip", func() port.Point { r := w.lay.lanes; return port.Point{X: r.Min.X + 3, Y: (r.Min.Y + r.Max.Y) / 2} }},
		{"blank space below the rows", func() port.Point { return port.Point{X: body.Min.X + body.Dx()/2, Y: body.Max.Y - 3} }},
		{"the scrollbar", func() port.Point { return port.Point{X: body.Max.X - 2, Y: body.Min.Y + body.Dy()/2} }},
		{"a code line's gutter", func() port.Point {
			p, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
			return port.Point{X: body.Min.X + 2, Y: p.Y}
		}},
		{"the header", func() port.Point {
			r := w.lay.head[w.whereIs(w.reviewTab())]
			return port.Point{X: r.Min.X + 30, Y: (r.Min.Y + r.Max.Y) / 2}
		}},
		{"the split divider", func() port.Point {
			r := w.lay.divider
			return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: r.Min.Y + r.Dy()/3}
		}},
		{"the file's gutter", func() port.Point { r := w.bodyOf(w.fileSide()); return port.Point{X: r.Min.X + 3, Y: r.Min.Y + 40} }},
	}
	for _, c := range cases {
		meCodeAt(t, s, l, body, "Edited")
		p := c.at()
		if p.X <= 0 || p.Y <= 0 {
			t.Fatalf("premise: %s not laid out (%v)", c.name, p)
		}
		s.frame()
		before := mePressState(s, l)
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X + 30, Y: p.Y + 30}, Button: port.ButtonSecondary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: p.X + 30, Y: p.Y + 30}, Button: port.ButtonSecondary})
		if after := mePressState(s, l); after != before {
			t.Fatalf("%s: a secondary press changed\n%s\nto\n%s", c.name, before, after)
		}
		q, item, _, off := meCodeAt(t, s, l, body, "Zero()")
		meCodeAt(t, s, l, body, "Edited")
		s.click(q, 1)
		s.frame()
		if id, ed := l.Focused(); id != item || ed.Selections().Main().Head != off || l.OffText {
			t.Fatalf("%s: the primary click after it put the caret on item %d, want %d at %d", c.name, id, item, off)
		}
	}
}

// P1 on the boxes: the comment box and the find box take no secondary
// press; nothing typed in them moves.
func TestMenuEverywhereNothingOnTheBoxes(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w
	meCodeAt(t, s, l, body, "Zero()")
	w.Run(s.h, CmdComment)
	s.frame()
	s.typ("words")
	s.frame()
	if w.comp == nil {
		t.Fatalf("premise: no comment box (%q)", w.Message())
	}
	r := w.lay.compBox
	before := mePressState(s, l)
	meRclick(s, port.Point{X: r.Min.X + 8, Y: (r.Min.Y + r.Max.Y) / 2}, 0)
	if after := mePressState(s, l); after != before || meMenuOf(w) != nil {
		t.Fatalf("on the comment box:\n%s\nto\n%s", before, after)
	}
}

// P2 in a results tab: the pressed excerpt, not the caret's.
func TestMenuEverywhereResults(t *testing.T) {
	r := newDefRigOf(t, landFiles())
	r.openMb("x.go:1-8", "a.go:1-6")
	w := r.w
	l := w.MultibufferList()
	body := w.reviewRect()
	p, item, ed, off := meCodeAt(t, r.surface, l, body, "Helper()")
	meCodeAt(t, r.surface, l, body, "Y()")
	meRclick(r.surface, p, 0)
	want := append(meLookRowsOf(w, true), meRowOf(w, "Paste", menuPaste))
	if got := meMenuOf(w); !slices.Equal(got, want) {
		t.Fatalf("menu %q, want %q", got, want)
	}
	if id, fe := l.Focused(); id != item || fe != ed || ed.Selections().Main().Head != off {
		t.Fatalf("the keys on item %d, want %d", id, item)
	}
	mePressRow(t, r.surface, "Go to definition")
	if a := r.ask(); a.name != "Helper" {
		t.Fatalf("asked %q", a.name)
	}
}

// P2 in a tour: the menu on a stop's code; none on its title or prose.
func TestMenuEverywhereTour(t *testing.T) {
	x, p := tourReady(t)
	w, s := x.l.W, x.s
	asked := menuAsking(w)
	body := w.bodyOf(w.whereIs(w.focusedTab()))
	at, item, _, _ := meCodeAt(t, s, p.list, body, "line 7")
	meRclick(s, at, 0)
	if got := meMenuOf(w); len(got) == 0 || got[0] != meRowOf(w, "Go to definition", CmdDefinition) {
		t.Fatalf("menu %q in a tour", got)
	}
	if id, _ := p.list.Focused(); id != item {
		t.Fatalf("the keys on item %d, want %d", id, item)
	}
	mePressRow(t, s, "Go to definition")
	if q := meAskedOn(t, s, asked); q.Name != "line" {
		t.Fatalf("asked %+v", q)
	}
	s.settle()
	before := mePressState(s, p.list)
	tr, _ := p.list.ItemRect(p.list.PaintedItems()[0].ID) // the tour's title
	meRclick(s, port.Point{X: body.Min.X + 40, Y: body.Min.Y + (tr.Min.Y+tr.Max.Y)/2}, 0)
	if after := mePressState(s, p.list); after != before {
		t.Fatalf("on the title:\n%s\nto\n%s", before, after)
	}
}

// ctrl-click (macOS's secondary press) opens it on the review's code too.
func TestMenuEverywhereCtrlClick(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	p, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	meRclick(s, p, port.ModCtrl)
	if meMenuOf(s.w) == nil {
		t.Fatal("no menu at a ctrl-click")
	}
}

// The menu open on the review's code, then the pressed item loses the
// keys behind it (a reload, an agent's edit): the row runs on no other.
func TestMenuEverywhereItemGone(t *testing.T) {
	s, l, body, asked := meMenuReview(t)
	w := s.w
	p, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	meRclick(s, p, 0)
	if meMenuOf(w) == nil {
		t.Fatal("premise: no menu")
	}
	_, other, _, _ := meCodeAt(t, s, l, body, "Edited") // as the item going would move the keys
	if id, _ := l.Focused(); id != other {
		t.Fatal("premise")
	}
	if meMenuOf(w) != nil {
		mePressRow(t, s, "Go to definition")
	}
	select {
	case a := <-asked:
		t.Fatalf("a lookup on another item: %+v", a)
	default:
	}
}

// A narrow window: the menu on the review's code stays inside it.
func TestMenuEverywhereNarrowWindow(t *testing.T) {
	s, l, _, _ := meMenuReview(t)
	s.size = port.Point{X: 700, Y: 500}
	s.frame()
	body := s.w.bodyOf(s.w.whereIs(s.w.reviewTab()))
	p, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	p.X = body.Max.X - 24 // past the line's end, at the window's right edge
	meRclick(s, p, 0)
	if b := s.w.lay.dropR; meMenuOf(s.w) == nil || b.Min.X < 0 || b.Max.X > s.size.X || b.Max.Y > s.size.Y || b.Max.X > p.X+1 {
		t.Fatalf("menu %v at %v in %v, pressed at %v", meMenuOf(s.w), b, s.size, p)
	}
}

// P1 on a file tab's chrome: the tab strip, a crumb, the gutter and the
// Keys tab take no secondary press.
func TestMenuEverywhereNothingOnTheFilePane(t *testing.T) {
	r := newDefRig(t)
	r.openTab("b.go")
	w := r.w
	fs := w.fileSide()
	cases := []struct {
		name string
		at   func() port.Point
	}{
		{"a tab", func() port.Point {
			sl := &w.lay.strips[fs]
			if len(sl.tabStrip.Tabs) < 2 {
				t.Fatal("premise: one tab")
			}
			a := sl.tabStrip.Tabs[1].Name
			return port.Point{X: sl.tabs.Min.X + a.X + a.W/2, Y: (sl.tabs.Min.Y + sl.tabs.Max.Y) / 2}
		}},
		{"a crumb", func() port.Point { h := w.lay.head[fs]; return port.Point{X: h.Min.X + 12, Y: (h.Min.Y + h.Max.Y) / 2} }},
		{"the gutter", func() port.Point { p := r.point("Helper"); return port.Point{X: w.fileRect().Min.X + 3, Y: p.Y} }},
	}
	for _, c := range cases {
		p := c.at()
		before := mePressState(r.surface, nil)
		meRclick(r.surface, p, 0)
		if after := mePressState(r.surface, nil); after != before || meMenuOf(w) != nil {
			t.Fatalf("%s: a secondary press changed\n%s\nto\n%s", c.name, before, after)
		}
	}
	w.Run(r.h, CmdKeysList)
	r.frame()
	if v := w.sides[w.kside].cur; v == nil || v.kind != kindKeys {
		t.Fatal("premise: no Keys tab")
	}
	b := w.bodyOf(w.kside)
	before := mePressState(r.surface, nil)
	meRclick(r.surface, port.Point{X: b.Min.X + 40, Y: b.Min.Y + 60}, 0)
	if after := mePressState(r.surface, nil); after != before || meMenuOf(w) != nil {
		t.Fatalf("the Keys tab:\n%s\nto\n%s", before, after)
	}
}

// P1: a secondary press that opens nothing keeps the walk's highlight (a
// mark as stopHere leaves it: the keys and the tab of that moment).
func TestMenuEverywhereKeepsTheWalksHighlight(t *testing.T) {
	s, _, body, _ := meMenuReview(t)
	w := s.w
	w.rv.here = &stopMark{from: 1, to: 2, keys: w.keys, tab: w.focusedTab()}
	s.frame()
	if w.rv.here == nil {
		t.Fatal("premise: the mark lapsed by itself")
	}
	meRclick(s, port.Point{X: body.Min.X + body.Dx()/2, Y: body.Max.Y - 3}, 0)
	if w.rv.here == nil || meMenuOf(w) != nil {
		t.Fatalf("a secondary press on blank space ended the walk's highlight (menu %q)", meMenuOf(w))
	}
}

// TestMenuEverywhereSecondaryThenModalButton: one button at a time, a right
// click on the close modal (whole, or its release lost with the window's
// focus) arms nothing, and the next click on Cancel works.
func TestMenuEverywhereSecondaryThenModalButton(t *testing.T) {
	for _, lost := range []bool{false, true} {
		r := newDefRig(t)
		r.openTab("b.go")
		r.typeText("x")
		r.frame()
		r.key("cmd-W")
		r.frame()
		cancel, ok := r.w.ModalButton(2)
		if r.w.modal == nil || !ok {
			t.Fatalf("premise: no close modal with Cancel (%q)", r.w.ModalText())
		}
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: cancel, Clicks: 1, Button: port.ButtonSecondary})
		if lost {
			r.w.Event(r.h, port.FocusEvent{})
		} else {
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: cancel, Button: port.ButtonSecondary})
		}
		r.frame()
		if r.w.modal == nil || r.w.modal.down != -1 || r.menu() != nil {
			t.Fatalf("lost=%v: a right click on Cancel did something (modal=%v, menu=%v)", lost, r.w.modal != nil, r.menu())
		}
		r.surface.click(cancel, 1)
		r.frame()
		if r.w.modal != nil {
			t.Fatalf("lost=%v: Cancel did nothing after the right click (down=%d, held=%v)", lost, r.w.modal.down, r.w.menuPressHeld)
		}
	}
}

// TestMenuEverywhereSecondaryPressDuringPrimaryDrag: a secondary press on
// code while a primary list or split drag is under way is ignored whole: no
// menu, the drag and its selection go on, the next drag still moves them.
func TestMenuEverywhereSecondaryPressDuringPrimaryDrag(t *testing.T) {
	for _, split := range []bool{false, true} {
		s, l, body, _ := meMenuReview(t)
		w := s.w
		p, _, ed, _ := meCodeAt(t, s, l, body, "Zero()")
		other, _, _, _ := meCodeAt(t, s, l, body, "Edited")
		start := port.Point{X: p.X, Y: p.Y}
		if split {
			div := w.lay.divider
			start = port.Point{X: (div.Min.X + div.Max.X) / 2, Y: div.Min.Y + div.Dy()/2}
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: start, Clicks: 1, Button: port.ButtonPrimary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: start.X + 24, Y: start.Y}, Button: port.ButtonPrimary})
		capture, dragSplit, at, sel := w.capture, w.dragSplit, w.split, ed.Selections().Main()
		if !split && capture == paneNone || split && !dragSplit {
			t.Fatalf("split=%v: premise: no drag under way", split)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: other, Clicks: 1, Button: port.ButtonSecondary})
		if meMenuOf(w) != nil || w.capture != capture || w.dragSplit != dragSplit || w.split != at || ed.Selections().Main() != sel {
			t.Fatalf("split=%v: the secondary press acted: menu %q capture %v/%v split %v/%v sel %v/%v", split, meMenuOf(w), w.capture, capture, w.split, at, ed.Selections().Main(), sel)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: start.X + 120, Y: start.Y}, Button: port.ButtonPrimary})
		if split && w.split == at || !split && ed.Selections().Main() == sel {
			t.Fatalf("split=%v: the drag stopped at the secondary press", split)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: start.X + 120, Y: start.Y}, Button: port.ButtonPrimary})
	}
}

type meCountHost struct {
	port.Host
	n int
}

func (h *meCountHost) Invalidate() { h.n++; h.Host.Invalidate() }

// TestMenuEverywhereStaleLineSaysSoNow: a secondary press on a line changed
// since the latest frame opens no menu and its words are painted at once.
func TestMenuEverywhereStaleLineSaysSoNow(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w
	p, _, ed, off := meCodeAt(t, s, l, body, "Zero()")
	snap := ed.Doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: off - 1, End: off + 3, Text: "Changed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ed.Doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	h := &meCountHost{Host: s.h}
	w.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
	if meMenuOf(w) != nil || !strings.Contains(w.Message(), "Line changed") || h.n == 0 {
		t.Fatalf("menu %q, words %q, repaints asked %d", meMenuOf(w), w.Message(), h.n)
	}
}
