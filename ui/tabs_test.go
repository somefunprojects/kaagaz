package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// R82, real tabs: one test (or more) per promise.

func newTabs(t *testing.T, files ...string) (*Workspace, *surface) {
	t.Helper()
	w, s, _ := newCrumbs(t, true, "", files[0], files...)
	return w, s
}

func (s *surface) open(name string) *tab {
	s.t.Helper()
	if err := s.w.Open(s.h, name, nil); err != nil {
		s.t.Fatal(err)
	}
	s.settle()
	if s.w.cur.path != name {
		s.t.Fatalf("%s opened, %s shown", name, s.w.cur.path)
	}
	return s.w.cur
}

// tabOrder is the strip's tabs as laid out by the last frame (all of
// them, shown or scrolled away), "" with no strip.
func (s *surface) tabOrder() string {
	var out []string
	for _, t := range s.w.lay.strips[0].tabsOf {
		out = append(out, t.file.path)
	}
	return strings.Join(out, " ")
}

func (s *surface) tabPiece(name string) (view.TabPlaced, bool) {
	for _, p := range s.w.lay.strips[0].tabStrip.Tabs {
		if s.w.lay.strips[0].tabsOf[p.Of].file.path == name {
			return p, true
		}
	}
	return view.TabPlaced{}, false
}

func (s *surface) at(p view.Piece) port.Point {
	r := s.w.lay.strips[0].tabs
	return port.Point{X: r.Min.X + p.X + p.W/2, Y: r.Min.Y + r.Dy()/2}
}

func (s *surface) pressTab(name string, close bool) {
	s.t.Helper()
	p, ok := s.tabPiece(name)
	if !ok {
		s.t.Fatalf("no tab %s shown in %q", name, s.tabOrder())
	}
	at := s.at(p.Name)
	if close {
		at = s.at(p.Close)
	}
	s.click(at, 1)
	s.settle()
}

// 1: two files or more show the strip above the header; one file, none.
func TestTabsStripWithTwoFiles(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	if w.lay.strips[0].tabs.Dy() != 0 || w.fileTitleRect().Min.Y != 0 {
		t.Fatalf("one file: a strip %v, header at %v", w.lay.strips[0].tabs, w.fileTitleRect())
	}
	one := w.fileRect()
	s.open("b.go")
	if w.lay.strips[0].tabs.Dy() != w.th.Space.ItemHead || w.fileTitleRect().Min.Y != w.lay.strips[0].tabs.Max.Y || w.fileRect().Min.Y != one.Min.Y+w.th.Space.ItemHead {
		t.Fatalf("two files: strip %v header %v file %v", w.lay.strips[0].tabs, w.fileTitleRect(), w.fileRect())
	}
	if !s.shows("a.go") || !s.shows("b.go") || !s.shows(view.CloseTabSign) {
		t.Fatalf("the strip painted %q", s.c.texts)
	}
	if slices.ContainsFunc(s.c.texts, func(x string) bool { return strings.Contains(x, "files open") }) {
		t.Fatal("the header still counts the files open")
	}
	s.pressTab("b.go", true)
	if w.lay.strips[0].tabs.Dy() != 0 || w.fileRect() != one {
		t.Fatalf("back to one file: strip %v file %v", w.lay.strips[0].tabs, w.fileRect())
	}
}

// 2: opening focuses the file's tab or appends one; the order never moves.
func TestTabsOpenAppendsOrFocuses(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go", "d/x.go")
	s.open("b.go")
	s.open("c.go")
	s.open("b.go") // focuses
	if got := s.tabOrder(); got != "a.go b.go c.go" || w.cur.path != "b.go" {
		t.Fatalf("tabs %q, shown %s", got, w.cur.path)
	}
	s.pressPiece(w.lay.fileHead.Crumbs[0].Piece) // by the crumbs: the root's list, then d's
	s.click(s.rowAt("d/"), 1)
	s.settle()
	s.click(s.rowAt("x.go"), 1)
	s.settle()
	if got := s.tabOrder(); got != "a.go b.go c.go d/x.go" || w.cur.path != "d/x.go" {
		t.Fatalf("after the crumbs: tabs %q, shown %s", got, w.cur.path)
	}
	s.pressTab("a.go", false)
	if got := s.tabOrder(); got != "a.go b.go c.go d/x.go" || w.cur.path != "a.go" {
		t.Fatalf("after a press: tabs %q, shown %s", got, w.cur.path)
	}
}

// 3: an unsaved tab shows the dot. Since tabs-a (R85b per document) a
// close that leaves its text shown in another view (here the results)
// just closes; the text stays there, unsaved.
func TestTabsUnsavedCloseRefused(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go")
	a := w.cur
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-2", "c.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	a.ed.ReplaceText(0, 0, "x")
	s.open("b.go")
	s.frame()
	if p, _ := s.tabPiece("a.go"); w.lay.strips[0].tabSpecs[p.Of].Unsaved != true || !s.shows(view.UnsavedTabSign) {
		t.Fatalf("no dot on a.go: %q", s.c.texts)
	}
	s.pressTab("a.go", true)
	if w.fileTab(a) != nil || w.ModalText() != "" || w.tabs["a.go"] != a || !a.doc.Modified() {
		t.Fatalf("a.go shown in the results: tab %v, prompt %q, doc kept %v", w.fileTab(a) != nil, w.ModalText(), w.tabs["a.go"] == a)
	}
	if !strings.Contains(w.MultibufferDump(), "xone") {
		t.Fatalf("the unsaved text left the results:\n%s", w.MultibufferDump())
	}
}

// 3: a tab whose save is owed is not closed either; R97 (2026-11-26): the
// close waits for the save's outcome in the modal and goes on once saved.
func TestTabsSavingCloseRefused(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	a := w.cur
	s.open("b.go")
	s.pressTab("a.go", false)
	a.ed.ReplaceText(0, 0, "x")
	a.doc.Save(false)
	waited := false
	if a.doc.SaveOwed() {
		if err := w.CloseFile(s.h, "a.go"); err != errAsking || w.fileTab(a) == nil {
			t.Fatalf("closed while saving: %v", err)
		}
		waited = true
	}
	a.doc.WaitSave()
	s.settle()
	if !waited {
		if err := w.CloseFile(s.h, "a.go"); err != nil {
			t.Fatalf("saved, and not closed: %v", err)
		}
	}
	if w.fileTab(a) != nil {
		t.Fatalf("saved, and not closed (modal %q)", w.ModalText())
	}
}

// 4: the cross, or standalone cmd-W, closes; the right neighbour shows,
// else the left. The last tab is not closed.
func TestTabsCloseShowsNeighbour(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go")
	s.open("b.go")
	s.open("c.go")
	s.pressTab("b.go", false)
	s.pressTab("b.go", true)
	if got := s.tabOrder(); got != "a.go c.go" || w.cur.path != "c.go" {
		t.Fatalf("closed b: tabs %q, shown %s (want the right neighbour)", got, w.cur.path)
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'W', Mods: port.ModCmd})
	s.settle()
	if got := w.strip(); len(got) != 1 || w.cur.path != "a.go" {
		t.Fatalf("cmd-W on the last: shown %s (want the left neighbour)", w.cur.path)
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'W', Mods: port.ModCmd})
	s.settle()
	if w.HasFile() || w.cur.path != "" {
		t.Fatalf("the last tab did not close: hasFile=%v path=%q", w.HasFile(), w.cur.path)
	}
}

// 4: a double-click on a cross closes one tab, and its second press does
// nothing where the strip was.
func TestTabsDoubleClickClosesOne(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go")
	s.open("b.go")
	s.open("c.go")
	p, _ := s.tabPiece("a.go")
	at := s.at(p.Close)
	sel := w.cur.ed.Selections().Main()
	s.click(at, 1)
	s.frame()
	s.click(at, 2)
	s.settle()
	if got := s.tabOrder(); got != "b.go c.go" {
		t.Fatalf("a double-click on a.go's cross left %q", got)
	}
	if w.cur.path != "c.go" || w.cur.ed.Selections().Main() != sel {
		t.Fatalf("the second press reached %s", w.cur.path)
	}
}

// 5:
// back never reads a closed file (the ruling after rev-keys-nav2): its
// place is passed over.
func TestTabsBackSkipsClosed(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go")
	a := w.cur
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-2", "c.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.setFocus(s.h, paneLeft)
	s.open("b.go") // a file shown: a.go's place is left
	if err := w.CloseFile(s.h, "a.go"); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdMbBack)
	s.settle()
	if w.fileTab(a) != nil || w.cur.path != "b.go" {
		t.Fatalf("back opened the closed a.go (shown %s)", w.cur.path)
	}
}

// 6: in a narrow pane the current tab is always shown, cut if it must be;
// the arrows scroll the rest; a review pane alone hides the strip.
func TestTabsNarrowCurrentShown(t *testing.T) {
	var names []string
	for i := range 12 {
		names = append(names, fmt.Sprintf("file_number_%02d_é.go", i))
	}
	w, s := newTabs(t, names...)
	for _, n := range names[1:] {
		s.open(n)
	}
	for _, width := range []float32{1100, 640, 320, 160} {
		s.size.X = width
		for _, n := range []string{names[0], names[6], names[11]} {
			if err := w.Open(s.h, n, nil); err != nil {
				t.Fatal(err)
			}
			s.settle()
			if _, ok := s.tabPiece(n); !ok {
				t.Fatalf("width %v: %s shown, its tab not in %+v", width, n, w.lay.strips[0].tabStrip.Tabs)
			}
			for _, p := range w.lay.strips[0].tabStrip.Tabs {
				if p.Box.X < 0 || p.Box.X+p.Box.W > w.lay.strips[0].tabs.Dx()+0.5 {
					t.Fatalf("width %v: a tab past the strip: %+v", width, p)
				}
			}
		}
	}
	s.size.X = 640
	w.Open(s.h, names[0], nil)
	s.settle()
	l := w.lay.strips[0].tabStrip
	if l.Prev.On || !l.Next.On {
		t.Fatalf("at the first tab: arrows %+v %+v", l.Prev, l.Next)
	}
	s.click(s.at(l.Next.Piece), 1)
	s.settle()
	if w.lay.strips[0].tabStrip.First != 1 || w.cur.path != names[0] {
		t.Fatalf("the right arrow: first %d, shown %s", w.lay.strips[0].tabStrip.First, w.cur.path)
	}
	if _, ok := s.tabPiece(names[0]); !ok {
		t.Fatal("scrolled away, the current tab is not shown")
	}
	w.cfg.Layout = LayoutFile
	w.setFocus(s.h, paneRight)
	s.settle()
	if w.lay.strips[0].tabs.Dx() > 0 && w.lay.strips[0].tabs.Dy() > 0 {
		t.Fatalf("a review pane alone has a strip: %v", w.lay.strips[0].tabs)
	}
}

// 7: each tab keeps its caret, selection and scroll.
func TestTabsKeepCaretAndScroll(t *testing.T) {
	long := strings.Repeat("line\n", 400)
	w, s, top := newCrumbs(t, true, "", "a.go", "a.go", "b.go")
	_ = top
	a := w.cur
	a.ed.ReplaceText(0, len(a.ed.Text()), long)
	a.doc.Save(false)
	a.doc.WaitSave()
	s.settle()
	a.ed.SelectRange(s.h, 1500, 1510)
	s.settle()
	sel, y := a.ed.Selections().Main(), a.ed.ScrollY()
	if y == 0 {
		t.Fatal("not scrolled to the selection")
	}
	s.open("b.go")
	s.pressTab("a.go", false)
	if a.ed.Selections().Main() != sel || a.ed.ScrollY() != y {
		t.Fatalf("back on a.go: %+v at %v, was %+v at %v", a.ed.Selections().Main(), a.ed.ScrollY(), sel, y)
	}
}

// 8: results are no file tab, and since tabs-a an edit in an excerpt adds
// none either: the results show it (R85b per document asks at their close).
func TestTabsExcerptEditAddsTab(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-2", "a.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got := s.tabOrder(); got != "" {
		t.Fatalf("a multibuffer made tabs: %q", got)
	}
	w.tabs["b.go"].ed.ReplaceText(0, 0, "x")
	s.settle()
	if got := s.tabOrder(); got != "" || w.cur.path != "a.go" || w.fileTab(w.tabs["b.go"]) != nil {
		t.Fatalf("an excerpt edit: tabs %q, shown %s", got, w.cur.path)
	}
	w.CloseMultibuffer(s.h)
	if p := w.ModalText(); !strings.Contains(p, "b.go: unsaved") {
		t.Fatalf("closing the only view of b.go's text: prompt %q", p)
	}
}

// A save that ended after the last poll still reaches the review when the
// tab is closed at once.
func TestTabsSaveThenCloseReloadsReview(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	a := w.cur
	a.ed.ReplaceText(0, 0, "x")
	s.open("b.go")
	w.reviewDirty.Store(false)
	a.doc.Save(false)
	a.doc.WaitSave()
	if err := w.CloseFile(s.h, "a.go"); err != nil {
		t.Fatal(err)
	}
	if !w.reviewDirty.Load() {
		t.Fatal("the save before the close never reloads the review")
	}
}

// Two tabs of one name say their directories.
func TestTabsNamesTellApart(t *testing.T) {
	got := tabNames([]*tab{{path: "a/x/doc.go"}, {path: "b/x/doc.go"}, {path: "main.go"}, {path: "c/doc.go"}})
	if want := []string{"a/x/doc.go", "b/x/doc.go", "main.go", "c/doc.go"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	got = tabNames([]*tab{{path: "a/doc.go"}, {path: "b/doc.go"}, {path: "c/z.go"}})
	if want := []string{"a/doc.go", "b/doc.go", "z.go"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// The tab strip row uses Space.ItemHead — the same row-height rule as review
// file and item heading rows (ListStyle.FileH / ItemH) across themes,
// densities, and font sizes — without shifting neighbours' heights.
func TestTabsRowHeightMatchesReviewHeadings(t *testing.T) {
	w, s := newTabs(t, "dir/a.go", "dir/b.go")
	s.open("dir/b.go")
	s.settle()
	for _, tc := range []struct {
		name string
		th   view.Theme
		want float32
	}{
		{"default dark", view.DefaultTheme(true), 32},
		{"default light", view.DefaultTheme(false), 32},
		{"compact dark", view.Theme{Density: view.DensityCompact}.Resolve(), 27},
		{"zoom 26", view.Theme{Code: port.FontSpec{Size: 26}}.Resolve(), 64},
	} {
		w.SetTheme(tc.th)
		s.settle()
		ls := w.th.ListStyle()
		got := w.lay.strips[0].tabs.Dy()
		if got != tc.want || got != w.th.Space.ItemHead || got != float32(ls.FileH) || got != float32(ls.ItemH) {
			t.Fatalf("%s: strip=%v want=%v ItemHead=%v FileH=%v ItemH=%v", tc.name, got, tc.want, w.th.Space.ItemHead, ls.FileH, ls.ItemH)
		}
		if w.fileTitleRect().Min.Y != w.lay.strips[0].tabs.Max.Y || w.fileTitleRect().Dy() != w.th.Space.PaneHeader {
			t.Fatalf("%s: header=%v strip=%v PaneHeader=%v", tc.name, w.fileTitleRect(), w.lay.strips[0].tabs, w.th.Space.PaneHeader)
		}
	}
	// Reset to default theme and verify tab click, pointer shape, and close button still hit cleanly.
	w.SetTheme(view.DefaultTheme(true))
	s.settle()
	tr := w.lay.strips[0].tabs
	pA, ok := s.tabPiece("dir/a.go")
	if !ok {
		t.Fatal("dir/a.go tab missing")
	}
	midY := tr.Min.Y + tr.Dy()/2
	if got := w.shapeAt(port.Point{X: tr.Min.X + pA.Name.X + pA.Name.W/2, Y: midY}); got != port.CursorPointer {
		t.Fatalf("pointer over tab = %v, want CursorPointer", got)
	}
	if got := w.shapeAt(port.Point{X: tr.Min.X + pA.Close.X + pA.Close.W/2, Y: midY}); got != port.CursorPointer {
		t.Fatalf("pointer over close = %v, want CursorPointer", got)
	}
	s.pressTab("dir/a.go", false)
	if w.cur.path != "dir/a.go" {
		t.Fatalf("click tab switched to %q, want dir/a.go", w.cur.path)
	}
	s.pressTab("dir/b.go", true)
	if len(w.strip()) != 1 || w.lay.strips[0].tabs.Dy() != 0 {
		t.Fatalf("close button: strip=%v tabs=%d", w.lay.strips[0].tabs, len(w.strip()))
	}
}
