package ui

// The right-click menu (menu.go): a secondary press on the file's text
// opens the commands that apply there; a row runs on its release; a wheel
// does nothing; every other gesture closes it and does nothing else.

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// paneFile is the file pane's name before the two sides (rev-nav-menu's tests use it).
const paneFile = paneLeft // the file role (job D: fileSide retired)

// rpress is a secondary press and its release at p.
func (r *defRig) rpress(p port.Point) {
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonSecondary})
}

// menu is the open menu's rows, "title key" each; nil when closed.
func (r *defRig) menu() []string {
	d := r.w.dropdown
	if !d.isMenu() {
		return nil
	}
	var out []string
	for _, row := range d.rows {
		out = append(out, strings.TrimSpace(row.text+" "+row.key))
	}
	return out
}

// menuRow is the middle of the painted row titled title.
func (r *defRig) menuRow(title string) port.Point {
	r.t.Helper()
	rr, h := r.w.lay.dropRows, r.w.th.Space.NoticeRow
	for i, row := range r.w.dropdown.rows {
		if row.text == title {
			return port.Point{X: rr.Min.X + 4, Y: rr.Min.Y + (float32(i)+0.5)*h}
		}
	}
	r.t.Fatalf("no row %q in %v", title, r.menu())
	return port.Point{}
}

func (r *defRig) caretAt() int { return r.w.cur.ed.Selections().Main().Head }

func (r *defRig) text() string { return r.w.cur.doc.Buf.Snapshot().Text().String() }

// row is a menu row as menu() says it, its key from the live keymap.
func (r *defRig) row(title, id string) string {
	k := r.w.keyHint(id)
	if s, ok := r.w.textKey(id); ok && !r.w.reservedKey(s) {
		k = KeyString(s)
	}
	return strings.TrimSpace(title + " " + k)
}

func (r *defRig) lookRows() []string {
	return []string{r.row("Go to definition", CmdDefinition), r.row("Find references", CmdReferences), r.row("Find implementations", CmdImplementations)}
}

func wantRows(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("menu %q, want %q", got, want)
	}
}

func TestMenuOpensAtThePointerWithWhatApplies(t *testing.T) {
	r := newDefRig(t)
	r.c.keep = true
	p := r.point("Helper")
	r.rpress(p)
	r.frame()
	wantRows(t, r.menu(), append(r.lookRows(), r.row("Rename symbol", CmdRename), r.row("Paste", menuPaste))...)
	if at := strings.Index(r.text(), "Helper") + 1; r.caretAt() != at || r.selected() != "" {
		t.Fatalf("caret %d (%q), want %d", r.caretAt(), r.selected(), at)
	}
	if b := r.w.lay.dropR; b.Min != p {
		t.Fatalf("menu at %v, pressed at %v", b.Min, p)
	}
	if !r.shows("Go to definition") || !r.shows(r.w.keyHint(CmdDefinition)) {
		t.Fatalf("not painted: %q", r.c.texts)
	}
	// a primary press then release on a row runs exactly it
	q := r.menuRow("Go to definition")
	r.press(q, 0)
	if r.menu() != nil {
		t.Fatal("the menu stayed open")
	}
	if a := r.ask(); a.name != "Helper" {
		t.Fatalf("asked %q", a.name)
	}
}

func TestMenuInsideASelectionKeepsIt(t *testing.T) {
	r := newDefRig(t)
	p := r.point("Helper")
	at := strings.Index(r.text(), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at+len("Helper"))
	r.frame()
	r.rpress(p)
	r.frame()
	if r.selected() != "Helper" {
		t.Fatalf("selection %q", r.selected())
	}
	wantRows(t, r.menu(), append(r.lookRows(), r.row("Rename symbol", CmdRename), r.row("Comment on selection", CmdComment), r.row("Copy", menuCopy), r.row("Paste", menuPaste))...)
	r.press(r.menuRow("Copy"), 0)
	if r.h.clip != "Helper" {
		t.Fatalf("copied %q", r.h.clip)
	}
	// outside the selection: the caret moves, the selection goes
	r.rpress(r.point("Other"))
	r.frame()
	if r.selected() != "" || r.caretAt() != strings.Index(r.text(), "Other")+1 {
		t.Fatalf("selection %q caret %d", r.selected(), r.caretAt())
	}
}

func TestMenuCommentIsTheCommentKey(t *testing.T) {
	r := newDefRig(t)
	p := r.point("Helper")
	at := strings.Index(r.text(), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at+len("Helper"))
	r.frame()
	r.rpress(p)
	r.frame()
	r.press(r.menuRow("Comment on selection"), 0)
	r.frame()
	if r.w.comp == nil || r.selected() != "Helper" {
		t.Fatalf("no comment box on the selection (%q, %q)", r.selected(), r.w.Message())
	}
	// a box open when the menu opens: as a press in the text, it closes
	r.typ("why")
	r.rpress(r.point("Other"))
	r.frame()
	if r.w.comp != nil || r.menu() == nil {
		t.Fatalf("box %v menu %v", r.w.comp != nil, r.menu())
	}
}

func TestMenuLeavesOutLookupsWithNoName(t *testing.T) {
	r := newDefRig(t)
	// on the tab before Helper(): no name there
	at := strings.Index(r.text(), "\tHelper")
	r.w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	g0, _ := r.w.cur.ed.CaretGeom()
	r.w.cur.ed.SelectRange(r.h, at+1, at+1)
	r.frame()
	g1, _ := r.w.cur.ed.CaretGeom()
	r.rpress(port.Point{X: r.w.fileRect().Min.X + (g0.X+g1.X)/2 - 2, Y: r.w.fileRect().Min.Y + g0.Baseline - 2})
	r.frame()
	wantRows(t, r.menu(), r.row("Paste", menuPaste))
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	// past the end of a line that ends in a name: no name there either
	p := r.point("Other")
	p.X += 400
	r.rpress(p)
	r.frame()
	if end := strings.Index(r.text(), "Other()") + len("Other()"); r.caretAt() != end {
		t.Fatalf("caret %d, want the line's end %d", r.caretAt(), end)
	}
	wantRows(t, r.menu(), r.row("Paste", menuPaste))
	// a press on a row and its release elsewhere runs nothing
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: r.menuRow("Paste"), Clicks: 1})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 5, Y: 600}})
	if r.h.paste != 0 {
		t.Fatal("pasted")
	}
	r.press(r.menuRow("Paste"), 0)
	if r.h.paste != 1 {
		t.Fatal("paste not asked")
	}
}

// Every gesture that closes the menu does nothing else.
func TestMenuClosesAndDoesNothingElse(t *testing.T) {
	r := newDefRig(t)
	open := func() (string, int) {
		r.t.Helper()
		r.rpress(r.point("Helper"))
		r.frame()
		if r.menu() == nil {
			r.t.Fatal("no menu")
		}
		return r.text(), r.caretAt()
	}
	same := func(how, text string, caret int) {
		r.t.Helper()
		r.frame()
		if r.menu() != nil {
			r.t.Fatalf("%s: the menu stayed open", how)
		}
		if r.text() != text || r.caretAt() != caret || r.selected() != "" {
			r.t.Fatalf("%s: the text or caret changed (caret %d, want %d)", how, r.caretAt(), caret)
		}
	}
	text, caret := open()
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	same("esc", text, caret)

	open()
	r.press(r.point("package"), 0) // a click elsewhere in the text: no caret move
	same("click in the text", text, caret)

	open()
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: r.point("package"), Clicks: 1})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: r.point("A()")})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: r.point("A()")})
	same("a drag", text, caret)

	open()
	r.press(port.Point{X: r.w.reviewRect().Min.X + 50, Y: r.w.reviewRect().Min.Y + 50}, 0)
	same("a click in the review pane", text, caret)
	if r.w.keysRole() != paneLeft {
		t.Fatal("the closing click moved the focus")
	}

	open()
	rows, top := r.menu(), r.w.cur.ed.ScrollY()
	r.w.Event(r.h, port.ScrollEvent{Pos: r.point("Other"), Delta: port.Point{Y: 300}})
	r.frame() // a wheel is taken and does nothing: the menu stays (front 2026-12-13)
	if !slices.Equal(r.menu(), rows) || r.text() != text || r.caretAt() != caret || r.selected() != "" || r.w.cur.ed.ScrollY() != top {
		t.Fatalf("the wheel: menu %q, want %q; caret %d, want %d; scroll %v, want %v", r.menu(), rows, r.caretAt(), caret, r.w.cur.ed.ScrollY(), top)
	}
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	same("esc after the wheel", text, caret)

	open()
	r.typ("a")
	same("a typed key", text, caret)

	open()
	r.key("cmd-W")
	same("cmd-W", text, caret)
	if r.w.tabs["a.go"] == nil || r.w.cur.path != "a.go" {
		t.Fatal("cmd-W that closed the menu closed the tab")
	}

	open()
	r.w.Event(r.h, port.FocusEvent{Focused: false})
	same("focus to the host", text, caret)
	r.w.Event(r.h, port.FocusEvent{Focused: true})

	open()
	r.size.X -= 40
	same("a resize", text, caret)

	open()
	r.w.Run(r.h, CmdFind)
	same("find", text, caret)
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	r.frame()

	open()
	r.w.show(r.open("b.go"))
	r.frame()
	if r.menu() != nil {
		t.Fatal("the menu outlived its file")
	}
}

// A host-reserved key that reaches the view while the menu is open closes it
// and does nothing else (the host keeps it otherwise).
func TestMenuHostKeyWhileOpen(t *testing.T) {
	r := newDefRig(t)
	k, _ := ParseKey("cmd-1")
	r.w.cfg.HostKeys = []port.Stroke{k}
	r.rpress(r.point("Helper"))
	r.frame()
	r.w.Event(r.h, k)
	r.frame()
	if r.menu() != nil || r.w.keysRole() != paneLeft {
		t.Fatal("a host key while open")
	}
}

func TestMenuAgainAtASecondPressAndOneAtATime(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper"))
	r.frame()
	caret := r.caretAt()
	q := r.point("package")
	// a second secondary press closes it and is taken whole (manager's class rule)
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: q, Clicks: 2, Button: port.ButtonSecondary})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: r.point("A()")})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: r.point("A()"), Button: port.ButtonSecondary})
	r.frame()
	if r.menu() != nil || r.caretAt() != caret || r.selected() != "" {
		t.Fatalf("menu %v caret %d (was %d) selection %q", r.menu(), r.caretAt(), caret, r.selected())
	}
	r.rpress(q) // the next one opens it there
	r.frame()
	if r.menu() == nil || r.w.lay.dropR.Min != q {
		t.Fatalf("menu %v at %v, want %v", r.menu(), r.w.lay.dropR.Min, q)
	}
	// the crumbs' list closes the menu's place, and the menu the list's
	r.w.openDrop(r.h, r.w.cfg.Root)
	r.settle()
	if r.menu() != nil || !r.w.dropdown.open() {
		t.Fatal("two popups")
	}
	far := r.point("more")
	far.Y += 300  // below the list
	r.rpress(far) // closes the list and does nothing else (R87); the next opens the menu
	r.frame()
	if r.menu() != nil || r.w.dropdown.open() {
		t.Fatal("the right-click that closed the crumbs' list did more")
	}
	r.rpress(far)
	r.frame()
	if r.menu() == nil {
		t.Fatal("no menu after the crumbs' list closed")
	}
	caret = r.caretAt()
	r.press(port.Point{X: r.w.fileTitleRect().Min.X + 30, Y: r.w.fileTitleRect().Min.Y + r.w.fileTitleRect().Dy()/2}, 0)
	r.frame()
	if r.w.dropdown.open() || r.caretAt() != caret {
		t.Fatal("the click that closed the menu did more")
	}
}

// A press before the menu's first paint is elsewhere: it closes it, and
// moves nothing.
func TestMenuPressBeforeItsPaint(t *testing.T) {
	r := newDefRig(t)
	p := r.point("Helper")
	r.rpress(p)
	caret := r.caretAt()
	r.press(port.Point{X: p.X + 4, Y: p.Y + 8}, 0)
	r.frame()
	if r.menu() != nil || r.caretAt() != caret || r.h.paste != 0 || len(r.asked) != 0 {
		t.Fatal("the press before the paint did more than close")
	}
}

func TestMenuStaysInTheWindow(t *testing.T) {
	r := newDefRig(t)
	for _, size := range []float32{9, 32} {
		r.w.codeSize = size
		r.w.sizeChanged()
		r.frame()
		for _, p := range []port.Point{{X: r.size.X - 2, Y: r.size.Y - 30}, {X: 2, Y: r.w.fileRect().Min.Y + 2}, {X: r.w.fileRect().Max.X - 1, Y: r.w.fileRect().Max.Y - 1}} {
			if _, ok := r.w.cur.ed.OffsetAt(port.Point{X: p.X - r.w.fileRect().Min.X, Y: p.Y - r.w.fileRect().Min.Y}); !ok || !in(r.w.fileRect(), p) {
				continue
			}
			r.rpress(p)
			r.frame()
			b := r.w.lay.dropR
			if r.menu() == nil {
				continue // a gutter, a mark: as before
			}
			if b.Min.X < 0 || b.Min.Y < 0 || b.Max.X > r.size.X || b.Max.Y > r.size.Y || b.Dx() <= 0 {
				t.Fatalf("size %v: menu %v outside the window %v", size, b, r.size)
			}
			r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
			r.frame()
		}
	}
}

// The review pane: the menu opens on its code (front ruling 2026-12-12,
// which cut "no menu in the review pane"); a secondary press on a head, a
// fold control, a tick, a button or blank space opens none and does nothing.
func TestMenuInTheReviewPaneOnlyOnCode(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w
	p, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	meRclick(s, p, 0)
	if meMenuOf(w) == nil {
		t.Fatal("no menu on the review's code")
	}
	s.press(port.KeyEscape, 0)
	for _, a := range []string{"fold", "mark", "markFile", "foldFile"} {
		q, ok := w.CodeActionPoint(1, a)
		if !ok {
			continue
		}
		before := mePressState(s, l)
		meRclick(s, q, 0)
		if after := mePressState(s, l); after != before || meMenuOf(w) != nil {
			t.Fatalf("on %s:\n%s\nto\n%s", a, before, after)
		}
	}
	before := mePressState(s, l)
	meRclick(s, port.Point{X: body.Min.X + body.Dx()/2, Y: body.Max.Y - 3}, 0) // blank space
	if after := mePressState(s, l); after != before || meMenuOf(w) != nil {
		t.Fatalf("on blank space:\n%s\nto\n%s", before, after)
	}
}

// An agent's edit while the menu is open: the lookup asks at the caret in
// the text as it is when the row is clicked (the caret follows the edit).
func TestMenuAfterAnAgentEdit(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper"))
	r.frame()
	r.put("a.go", "func A() {", "// the agent's line\nfunc A() {")
	if r.menu() == nil {
		t.Fatal("an edit closed the menu")
	}
	r.press(r.menuRow("Go to definition"), 0)
	if a := r.ask(); a.name != "Helper" {
		t.Fatalf("asked %q", a.name)
	}
}

// ctrl-click as the backend tells it on macOS: the secondary button with ctrl held.
func TestMenuCtrlClick(t *testing.T) {
	r := newDefRig(t)
	p := r.point("Helper")
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCtrl, Clicks: 1, Button: port.ButtonSecondary})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: port.ModCtrl})
	r.frame()
	if r.menu() == nil || len(r.asked) != 0 {
		t.Fatalf("menu %v, asked %d", r.menu(), len(r.asked))
	}
}

// A narrow window: the menu stays inside it, flipped left at the edge.
func TestMenuNarrowWindow(t *testing.T) {
	r := newDefRig(t)
	r.size.X = 260
	r.frame()
	p := r.point("Helper")
	p.X = r.w.fileRect().Max.X - 3
	r.rpress(p)
	r.frame()
	if b := r.w.lay.dropR; r.menu() == nil || b.Min.X < 0 || b.Max.X > r.size.X || b.Max.X > p.X+1 {
		t.Fatalf("menu %v at %v in a window %v wide", r.menu(), b, r.size.X)
	}
}

// The one event that closes the menu does nothing else, with any modifiers;
// the next acts as ever, a held key's repeat too (front ruling 2026-11-24:
// no hold after the closing event).
func TestMenuClosingKeyAloneTakesNothing(t *testing.T) {
	r := newDefRig(t)
	for _, k := range []string{"cmd-Z", "ctrl-G", "alt-up", "shift-left", "cmd-shift-K", "backspace", "enter", "F2"} {
		r.typeText("x")
		r.frame()
		r.rpress(r.point("Helper"))
		r.frame()
		text, caret, comp := r.text(), r.caretAt(), r.w.comp
		r.key(k)
		r.frame()
		if r.menu() != nil || r.text() != text || r.caretAt() != caret || r.w.comp != comp || r.w.inp != nil {
			t.Fatalf("%s: the key that closed the menu acted", k)
		}
	}
	r.rpress(r.point("Helper"))
	r.frame()
	text := r.text()
	r.typ("a") // closes it: taken
	r.frame()
	if r.menu() != nil || r.text() != text {
		t.Fatal("the letter that closed the menu was typed")
	}
	r.typ("a") // the next acts
	r.key("enter")
	r.frame()
	if r.text() == text || !strings.Contains(r.text(), "a\n") {
		t.Fatal("the key after the closing one did nothing")
	}
}

// A composition starting while the menu is open: its first event closes the
// menu and is taken; the input method's next events act as ever.
func TestMenuCompositionWhileOpenClosesIt(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper"))
	r.frame()
	ti, at, text := r.w.TextInput(), r.caretAt(), r.text()
	ti.SetMarkedRange(at, at)
	r.frame()
	if r.menu() != nil || r.text() != text {
		t.Fatal("the composition's first event did more than close")
	}
	ti.ReplaceText(at, at, "k")
	r.frame()
	if r.text() == text {
		t.Fatal("typing after it was taken")
	}
}

// cmd-W with unsaved edits while the menu is open: that cmd-W closes the
// menu only; held (no key-up between, as on macOS) it does nothing more
// (the held-key rule: the menu is a surface that takes the keys,
// keys-held); after its key-up the next asks as R85b says; the prompt's
// own keys answer it.
func TestMenuCloseKeyAndThePrompt(t *testing.T) {
	r := newDefRig(t)
	r.openTab("b.go") // two tabs: a.go's close asks
	r.typeText("x")
	r.frame()
	r.rpress(r.point("Helper"))
	r.frame()
	r.key("cmd-W")
	r.frame()
	if r.menu() != nil || r.w.ModalText() != "" {
		t.Fatalf("menu %v prompt %q", r.menu(), r.w.ModalText())
	}
	r.key("cmd-W") // the same key, held
	r.frame()
	if r.w.ModalText() != "" {
		t.Fatalf("the held cmd-W that closed the menu asked: %q", r.w.ModalText())
	}
	r.w.Event(r.h, port.KeyRelease{Key: port.KeyRune, Rune: 'W'})
	r.key("cmd-W")
	r.frame()
	if !strings.Contains(r.w.ModalText(), "a.go: unsaved") {
		t.Fatalf("prompt %q", r.w.ModalText())
	}
	r.rpress(r.point("Helper")) // the prompt takes the pointer
	r.frame()
	if r.menu() != nil {
		t.Fatal("a menu under the prompt")
	}
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	r.frame()
	if r.w.ModalText() != "" || r.w.tabs["a.go"] == nil {
		t.Fatal("esc did not keep editing")
	}
}

// Find references from the menu lands as its key's does: the results tab of
// the list side, then back to the press (the one results path).
func TestMenuReferencesOpenTheResultsTab(t *testing.T) {
	r := newRefsRig(t, landFiles())
	r.rpress(r.point("Helper"))
	r.frame()
	r.press(r.menuRow("Find references"), 0)
	a := r.ask()
	a.answer <- goplsHits(useA, declB, declC)
	r.settle()
	if v := r.w.sides[paneRight].cur; r.w.Multibuffer() == nil || v == nil || v.kind != kindResults || r.w.Message() != "3 references to Helper" {
		t.Fatalf("no results tab: %q", r.w.Message())
	}
	// a right-click on the results' code opens the menu there (front ruling
	// 2026-12-12, which cut "opens nothing there"); a key closes it
	p, _, _, _ := meCodeAt(t, r.surface, r.w.MultibufferList(), r.w.reviewRect(), "Helper")
	r.rpress(p)
	r.frame()
	if r.menu() == nil {
		t.Fatal("no menu on the results' code")
	}
	r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
	r.frame()
	if !r.w.Run(r.h, CmdMbBack) {
		t.Fatal("no back")
	}
	r.frame()
	if r.w.cur.path != "a.go" || r.caretAt() != strings.Index(defSrc, "Helper")+1 {
		t.Fatalf("back went to %s at %d", r.w.cur.path, r.caretAt())
	}
}

// The outline's dropdown and the menu are one popup: either opening closes
// the other; a press on the outline's crumb while the menu is open only
// closes the menu.
func TestMenuAndOutlineOneAtATime(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper")) // the caret in func A: the header names it
	r.frame()
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	r.frame()
	if !r.w.Run(r.h, CmdOutline) {
		t.Fatal("no outline")
	}
	r.frame()
	far := r.point("more")
	far.Y += 300  // below the outline's list
	r.rpress(far) // closes the outline and does nothing else (R87); the next opens the menu
	r.frame()
	if r.menu() != nil || r.w.dropdown.open() {
		t.Fatalf("the right-click that closed the outline did more: menu %v", r.menu())
	}
	r.rpress(far)
	r.frame()
	if r.menu() == nil || r.w.dropdown.dir == outlineKey {
		t.Fatalf("menu %v, outline open %v", r.menu(), r.w.dropdown.dir == outlineKey)
	}
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	r.rpress(r.point("Helper")) // in func A again: the header names it
	r.frame()
	r.w.Run(r.h, CmdOutline) // the host's command while the menu is open
	r.frame()
	if r.menu() != nil || r.w.dropdown.dir != outlineKey {
		t.Fatal("the outline did not take the menu's place")
	}
	r.w.closeDrop(r.h)
	r.rpress(r.point("Helper"))
	r.frame()
	d := r.w.lay.fileHead.Decl
	if d.W <= 0 {
		t.Fatal("no declaration crumb")
	}
	tl := r.w.fileTitleRect()
	r.press(port.Point{X: tl.Min.X + d.X + d.W/2, Y: tl.Min.Y + tl.Dy()/2}, 0)
	r.frame()
	if r.w.dropdown.open() {
		t.Fatalf("the press that closed the menu opened %q", r.w.dropdown.dir)
	}
}

// Two sides: the file on the left, the review on the right. A press on the
// right side while the menu is open only closes it: focus, the review's
// caret and the file stay.
func TestMenuPressOnTheOtherSideOnlyCloses(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper"))
	r.frame()
	text, caret := r.text(), r.caretAt()
	rv := r.w.reviewRect()
	for _, b := range []port.PointerButton{port.ButtonPrimary, port.ButtonSecondary} {
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: rv.Min.X + 60, Y: rv.Min.Y + 60}, Clicks: 1, Button: b})
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: rv.Min.X + 90, Y: rv.Min.Y + 120}})
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: rv.Min.X + 90, Y: rv.Min.Y + 120}, Button: b})
		r.frame()
		if r.menu() != nil || r.w.keysRole() != paneLeft || r.text() != text || r.caretAt() != caret {
			t.Fatalf("button %v: menu %v focus %v", b, r.menu(), r.w.keysRole())
		}
		r.rpress(r.point("Helper"))
		r.frame()
	}
}
