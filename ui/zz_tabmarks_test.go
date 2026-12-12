package ui

// R123 (amends R48(2)): one setting, Config.TabMarks, off by default. Off,
// no code view draws a tab (no indent guide, no tab glyph); on, every code
// view draws every tab; Toggle Tab Marks flips it for the session, repaints
// every view in the next frame and moves nothing.

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// tmCanvas counts the tab marks a frame draws: a 1 px fill in the theme's
// IndentGuide, a "→" glyph in its TabMark.
type tmCanvas struct {
	testCanvas
	guide, mark port.Color
	n           int
}

func (c *tmCanvas) Fill(r port.Rect, col port.Color) {
	if col == c.guide && r.Max.X-r.Min.X == 1 {
		c.n++
	}
}

func (c *tmCanvas) Glyphs(l *port.ShapedLine, from, to int, _ port.Point, col port.Color) {
	if col == c.mark && from >= 0 && to <= len(l.Text) && from <= to && l.Text[from:to] == "→" {
		c.n++
	}
}

// tmMarks settles the workspace and counts the tab marks of one frame.
func tmMarks(s *surface) int {
	s.t.Helper()
	s.settle()
	c := &tmCanvas{guide: s.w.th.IndentGuide, mark: s.w.th.TabMark}
	s.w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, c, testShaper{W: 8})
	if c.depth != 0 {
		s.t.Fatalf("a frame left %d clips open", c.depth)
	}
	return c.n
}

// tmToggle runs Toggle Tab Marks.
func tmToggle(t *testing.T, s *surface) {
	t.Helper()
	if !s.w.Run(s.h, CmdToggleTabMarks) {
		t.Fatal("Toggle Tab Marks refused")
	}
}

// tmOffOn: what is on the screen draws no mark off, and some (want) on,
// switched by the command; it is left off.
func tmOffOn(t *testing.T, s *surface, what string, want bool) {
	t.Helper()
	if s.w.cfg.TabMarks {
		t.Fatalf("%s: premise: the setting is on", what)
	}
	if n := tmMarks(s); n != 0 {
		t.Errorf("%s, off: %d tab marks drawn, want none", what, n)
	}
	tmToggle(t, s)
	if n := tmMarks(s); (n > 0) != want {
		t.Errorf("%s, on: %d tab marks drawn, want some: %v", what, n, want)
	}
	tmToggle(t, s)
	if n := tmMarks(s); n != 0 {
		t.Errorf("%s, off again: %d tab marks drawn", what, n)
	}
}

// tmShared: every code view the workspace holds reads the one value.
func tmShared(t *testing.T, w *Workspace) (views int) {
	t.Helper()
	one := &w.cfg.TabMarks
	ed := func(what string, e *view.Editor) {
		if e.TabMarks != one {
			t.Errorf("%s: TabMarks %p (the setting %p)", what, e.TabMarks, one)
		}
		views++
	}
	list := func(what string, l *view.List) {
		if l.TabMarks != one {
			t.Errorf("%s: TabMarks %p (the setting %p)", what, l.TabMarks, one)
		}
		views++
	}
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			switch v.kind {
			case kindFile:
				ed("file tab "+v.file.path, v.ed)
			case kindResults:
				list("results tab "+v.res.title, v.res.list)
			}
		}
	}
	if l := w.reviewCode(); l != nil {
		list("the review", l)
	}
	return views
}

// tmBase: t.go has tabs in its indentation and after its text; rm.go's
// only tab is on the line its change removes; doc.md's only tab is past
// where its one long line wraps.
func tmLoop(t *testing.T) (*Loop, *surface) {
	base := map[string]string{
		"t.go":   "package a\n\nfunc F() {\n\tx := 1\t// one\n\tif x > 0 {\n\t\tx++\n\t}\n}\n",
		"rm.go":  "package a\n\nfunc G() {\n\tgone()\n}\n",
		"doc.md": strings.Repeat("word ", 60) + "\tend\n",
	}
	disk := map[string]string{
		"t.go":  strings.Replace(base["t.go"], "x := 1", "x := 2", 1),
		"rm.go": "package a\n\nfunc G() {\n}\n",
	}
	l, s := chgLoop(t, base, disk, "t.go")
	s.w.Event(s.h, port.FocusEvent{Focused: true})
	return l, s
}

func tmOpen(t *testing.T, s *surface, path string) {
	t.Helper()
	if err := s.w.Open(s.h, path, nil); err != nil {
		t.Fatal(err)
	}
	s.until("open "+path, func() bool { return s.w.cur != nil && s.w.cur.path == path && !s.w.Busy() })
}

func tmItem(t *testing.T, w *Workspace, path string) *reviewdoc.Item {
	t.Helper()
	for _, it := range w.rv.shown.Items {
		if it.NewPath == path {
			return it
		}
	}
	t.Fatalf("no review item of %s", path)
	return nil
}

func tmTour(t *testing.T, s *surface, spec string) {
	t.Helper()
	title, parts, ps := wire.ParseTour("# T\n\nStop.\n" + spec + "\n")
	if len(ps) > 0 {
		t.Fatalf("tour refused: %v", ps)
	}
	for i := range parts {
		if st := parts[i].Stop; st != nil {
			r := *st
			r.Path = filepath.Join(s.w.cfg.Root, r.Path)
			parts[i].Stop = &r
		}
	}
	req := wire.ShowRequest{Kind: wire.ShowTour, Title: title, Tour: parts, From: wire.Origin{Program: "kgz tour"}}
	_, xs, err := NewControl(s.w, wire.NewHub(nil)).checks().showTour(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.w.openTour(s.h, req.Title, req.Tour, xs, false); err != nil {
		t.Fatal(err)
	}
}

// tmAlone shows the results tab whose title starts with title alone: its
// side has the keys and shows it, and LayoutFile shows that side only.
func tmAlone(t *testing.T, s *surface, title string) {
	t.Helper()
	w := s.w
	for _, p := range w.results() {
		if !strings.HasPrefix(p.title, title) {
			continue
		}
		v := w.resultsTab(p)
		side := w.whereIs(v)
		if side == paneNone {
			t.Fatalf("premise: %s is no tab", p.title)
		}
		w.cfg.Layout = LayoutFile
		w.setCur(side, v)
		w.focusSide(s.h, side)
		s.settle()
		if w.kside != side || w.sides[side].cur != v {
			t.Fatalf("premise: %s is not shown with the keys", p.title)
		}
		return
	}
	t.Fatalf("no results tab %q", title)
}

// Every file-tab kind, one at a time on the screen (LayoutFile: the side
// with the keys alone).
func TestTabMarksFileTabs(t *testing.T) {
	_, s := tmLoop(t)
	w := s.w
	w.cfg.Layout = LayoutFile
	w.setFocus(s.h, paneLeft)
	tmOffOn(t, s, "a file tab", true)

	tmOpen(t, s, "rm.go")
	tmOffOn(t, s, "a file tab with no tab in its text", false)
	snap := w.cur.doc.Buf.Snapshot()
	w.cur.ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(3), snap.Text().LineStart(3))
	if !w.Run(s.h, CmdToggleRemoved) {
		t.Fatal("removed lines refused")
	}
	tmOffOn(t, s, "removed lines in a file tab", true)

	tmOpen(t, s, "doc.md")
	tmOffOn(t, s, "a Markdown file tab, the tab on a wrapped line's continuation row", true)
	_, rows := w.cur.ed.PaintedRows()
	if len(rows) == 0 || rows[0].Rows < 2 {
		t.Fatalf("premise: doc.md's line does not wrap: %+v", rows)
	}
	if n := tmShared(t, w); n < 3 {
		t.Errorf("%d views checked, want the three file tabs", n)
	}
}

// The review, alone and beside the file (split), its removed rows, the
// Open Old Version tab, a tour and a results tab.
func TestTabMarksReviewAndLists(t *testing.T) {
	_, s := tmLoop(t)
	w := s.w
	w.cfg.Layout = LayoutFile
	w.toReview(s.h)
	s.until("the review", func() bool { return w.CodeView() && w.rv.shown != nil && len(w.rv.shown.Items) >= 2 && !w.Busy() })
	tmOffOn(t, s, "the review", true)

	// the review of rm.go alone: its only tab is on the removed row
	w.setFolds(true, tmItem(t, w, "t.go").Content)
	tmOffOn(t, s, "removed rows in the review", true)
	w.setFolds(false, tmItem(t, w, "t.go").Content)

	w.cfg.Layout = LayoutSplit
	tmOffOn(t, s, "the review beside the file", true)

	w.openOldOf(s.h, tmItem(t, w, "t.go"))
	tmAlone(t, s, "old")
	tmOffOn(t, s, "Open Old Version", true)
	tmTour(t, s, "t.go:4-6")
	tmAlone(t, s, "T")
	tmOffOn(t, s, "a tour", true)
	if err := r4OpenResults(w, s, "res", "t.go:4-6"); err != nil {
		t.Fatal(err)
	}
	tmAlone(t, s, "res")
	tmOffOn(t, s, "a results tab", true)
	if n := tmShared(t, w); n < 4 {
		t.Errorf("%d views checked, want the file tab, the review, the old version, the tour and the results", n)
	}
}

// The toggle with the review, a tour and the old version open: the next
// frame draws them, and nothing laid out moves (rows, tops, carets,
// selections). A view opened after the toggle comes up as the setting is.
func TestTabMarksToggleMovesNothing(t *testing.T) {
	_, s := tmLoop(t)
	w := s.w
	w.toReview(s.h)
	s.until("the review", func() bool { return w.CodeView() && w.rv.shown != nil && len(w.rv.shown.Items) >= 2 && !w.Busy() })
	w.openOldOf(s.h, tmItem(t, w, "t.go"))
	tmTour(t, s, "t.go:4-6")
	s.settle()
	type look struct {
		rows  []view.PaintedLine
		top   int
		sel   selection.Set
		lists [][]view.PaintedItem
	}
	see := func() look {
		var l look
		_, rows := w.cur.ed.PaintedRows()
		l.rows, l.top, l.sel = slices.Clone(rows), w.cur.ed.TopLine(), w.cur.ed.Selections()
		for _, p := range w.results() {
			l.lists = append(l.lists, slices.Clone(p.list.PaintedItems()))
		}
		if c := w.reviewCode(); c != nil {
			l.lists = append(l.lists, slices.Clone(c.PaintedItems()))
		}
		return l
	}
	if n := tmMarks(s); n != 0 {
		t.Fatalf("off: %d marks", n)
	}
	before := see()
	if len(before.lists) < 2 {
		t.Fatalf("premise: %d lists painted, want the tour, the old version and the review", len(before.lists))
	}
	tmToggle(t, s)
	c := &tmCanvas{guide: w.th.IndentGuide, mark: w.th.TabMark}
	w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, c, testShaper{W: 8}) // the next frame, unsettled
	if c.n == 0 {
		t.Error("on: the next frame draws no mark")
	}
	if after := see(); !reflect.DeepEqual(after, before) {
		t.Errorf("the toggle moved something:\n%+v\n%+v", before, after)
	}
	// opened after the toggle: a results tab and its item editors
	if err := r4OpenResults(w, s, "late", "t.go:4-6"); err != nil {
		t.Fatal(err)
	}
	tmAlone(t, s, "late")
	if n := tmMarks(s); n == 0 {
		t.Error("a results tab opened while on draws no mark")
	}
	tmShared(t, w)
}

// Toggle Tab Marks is a look of the window: it runs in the Keys tab (the
// reviewer's TestZZTabMarksReviewKeysTabAllowsToggle) and leaves an open
// find box and an open comment box as they are.
func TestTabMarksToggleKeepsBoxes(t *testing.T) {
	_, s := tmLoop(t)
	w := s.w
	w.setFocus(s.h, paneLeft)
	if !w.Run(s.h, CmdFind) || w.inp == nil {
		t.Fatal("premise: no find box")
	}
	in := w.inp
	tmToggle(t, s)
	if !w.cfg.TabMarks || w.inp != in {
		t.Errorf("in the find box: on %v, the box kept %v", w.cfg.TabMarks, w.inp == in)
	}
	if n := tmMarks(s); n == 0 {
		t.Error("in the find box: the file draws no mark")
	}
	w.closeInput(s.h, true)
	tmToggle(t, s)
	if !w.Run(s.h, CmdComment) || w.comp == nil {
		t.Fatal("premise: no comment box")
	}
	comp := w.comp
	tmToggle(t, s)
	if !w.cfg.TabMarks || w.comp != comp {
		t.Errorf("in the comment box: on %v, the box kept %v", w.cfg.TabMarks, w.comp == comp)
	}
	// the same by a key the host binds (Workspace.key, not Run)
	st, _ := ParseKey("ctrl-alt-T")
	k, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{CmdToggleTabMarks: {st}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.cfg.Keys = &k
	w.Event(s.h, st)
	if w.cfg.TabMarks || w.comp != comp {
		t.Errorf("a key in the comment box: on %v (want off), the box kept %v", w.cfg.TabMarks, w.comp == comp)
	}
	w.parkComposer(s.h)
	if !w.Run(s.h, CmdFind) || w.inp == nil {
		t.Fatal("premise: no find box")
	}
	in = w.inp
	w.Event(s.h, st)
	if !w.cfg.TabMarks || w.inp != in {
		t.Errorf("a key in the find box: on %v, the box kept %v", w.cfg.TabMarks, w.inp == in)
	}
}
