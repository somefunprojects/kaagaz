package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Everything is a tab, job A: the sides model with today's screen. One
// test or more per promise of the brief, and the attacks on them.

// searchFor runs a search for q from the search box.
func (s *surface) searchFor(q string) {
	s.t.Helper()
	s.search()
	s.typ(q)
	s.press(port.KeyEnter, 0)
	s.settle()
}

// sideTitles is what side p's tabs say, in order.
func sideTitles(w *Workspace, p paneID) string {
	var out []string
	for _, v := range w.sides[p].tabs {
		switch v.kind {
		case kindFile:
			out = append(out, v.file.path)
		case kindReview:
			out = append(out, reviewTabName)
		case kindResults:
			out = append(out, v.res.title)
		}
	}
	return strings.Join(out, " ")
}

func searchHits(w *Workspace, s *surface, f *fakeSearch, qs ...string) {
	for _, q := range qs {
		f.res[q] = hits(false, false, "a.go:1", "a.go:2", "b.go:1")
	}
}

// 1, 2: each search opens a tab titled by it in the right side, beside the
// review; closing one leaves the others; cmd-alt-R reaches the review; the
// same query again shows its tab again, refreshed, and opens no other.
func TestTabsAThreeSearchesAreThreeTabs(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta", "gamma", "größe ✓")
	for _, q := range []string{"beta", "gamma", "größe ✓"} {
		s.searchFor(q)
		if w.Focus() != "results" || w.CaretIn() != "results" || w.listResults() == nil || w.listResults().title != q {
			t.Fatalf("search %q: focus %q caret %q: %q", q, w.Focus(), w.CaretIn(), w.Message())
		}
	}
	if got := sideTitles(w, paneRight); got != "Review beta gamma größe ✓" {
		t.Fatalf("right side: %q", got)
	}
	if got := sideTitles(w, paneLeft); got != "a.go" {
		t.Fatalf("left side: %q", got)
	}
	s.frame()
	if n := len(w.lay.strips[paneRight].tabStrip.Tabs); n == 0 || w.lay.strips[paneRight].tabSpecs[3].Name != "größe ✓" {
		t.Fatalf("the right strip: %d tabs, %+v", n, w.lay.strips[paneRight].tabSpecs)
	}
	if len(w.lay.strips[paneLeft].tabStrip.Tabs) != 0 {
		t.Fatal("one file: the left side has no strip (R82)")
	}
	// the middle one closed: the others stay, the review one key away
	s.key("cmd-shift-[")
	if w.listResults().title != "gamma" {
		t.Fatalf("cmd-shift-[: %q", w.listResults().title)
	}
	s.key("cmd-W")
	s.settle()
	if got := sideTitles(w, paneRight); got != "Review beta größe ✓" || w.listResults() == nil || w.listResults().title != "größe ✓" || w.Focus() != "results" {
		t.Fatalf("after closing gamma: %q, focus %q", got, w.Focus())
	}
	s.key("cmd-alt-R")
	if w.Focus() != "review" || w.listResults() != nil || w.sides[paneRight].cur.kind != kindReview {
		t.Fatalf("cmd-alt-R: focus %q", w.Focus())
	}
	// the same query: its tab again, no new one; asked with the keys in
	// the review's side, it moves to the other side (job E, round 1 ruling
	// (b): the side read never changes)
	s.searchFor("beta")
	if got := sideTitles(w, paneRight); got != "Review größe ✓" || sideTitles(w, paneLeft) != "a.go beta" || w.listResults().title != "beta" || w.Focus() != "results" || len(w.results()) != 2 {
		t.Fatalf("beta again: %q | %q, shown %q", sideTitles(w, paneLeft), got, w.listResults().title)
	}
}

// 3: cmd-alt-R from a file tab goes to the review, and is never the text
// view's reload: the unsaved text stays (R86).
func TestTabsAReviewKeyIsNotReload(t *testing.T) {
	w, s, _ := newSearch(t)
	w.cur.ed.ReplaceText(0, 0, "typed ")
	s.settle()
	s.key("cmd-alt-R")
	s.settle()
	if w.Focus() != "review" || !strings.HasPrefix(w.cur.doc.Buf.Snapshot().Text().String(), "typed ") || !w.cur.doc.Modified() {
		t.Fatalf("cmd-alt-R: focus %q, text %q", w.Focus(), w.cur.doc.Buf.Snapshot().Text().String()[:12])
	}
	for _, h := range w.Hints() {
		if strings.Contains(h, "cmd-alt-R") && !strings.Contains(h, "review") {
			t.Fatalf("a hint still says cmd-alt-R does something else: %q", h)
		}
	}
}

// 1: next and previous wrap round in the focused side; cmd-alt-\ moves the
// keys and Focus follows; held cmd-W walks through results, stops at the
// review with its sentence, and never reaches the other side.
func TestTabsAStepsWrapAndCloseStopsAtTheReview(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta", "gamma")
	s.searchFor("beta")
	s.searchFor("gamma")
	s.key("cmd-shift-]")
	if w.Focus() != "review" {
		t.Fatalf("next from the last tab: %q", w.Focus())
	}
	s.key("cmd-shift-[")
	if w.listResults() == nil || w.listResults().title != "gamma" {
		t.Fatal("previous from the first tab does not wrap to the last")
	}
	s.key("cmd-alt-\\")
	if w.Focus() != "file" || w.CaretIn() != "file" {
		t.Fatalf("cmd-alt-\\: %q %q", w.Focus(), w.CaretIn())
	}
	if !w.Run(s.h, CmdTabNext) || w.Focus() != "file" {
		t.Fatal("one file: next stays on it")
	}
	s.key("cmd-alt-\\")
	if w.Focus() != "results" || w.listResults().title != "gamma" {
		t.Fatalf("back: %q", w.Focus())
	}
	for range 6 { // a held cmd-W
		s.key("cmd-W")
		s.settle()
	}
	// closing every open tab leaves the empty state, one side, no strip, no modal
	if got := sideTitles(w, paneRight); got != "" || w.twoSides() || w.HasFile() || !w.EmptyShown() {
		t.Fatalf("held cmd-W: right=%q hasFile=%v empty=%v focus=%q", got, w.HasFile(), w.EmptyShown(), w.Focus())
	}
	if w.ModalText() != "" {
		t.Fatalf("held cmd-W opened modal %q", w.ModalText())
	}
	s.frame()
	if len(w.lay.strips[paneLeft].tabStrip.Tabs) != 0 || w.lay.divider.Dx() != 0 {
		t.Fatal("empty state: no strip, no divider")
	}
}

// 4: unsaved text only a results tab shows asks at its close; shown in a
// file tab too, it just closes; cmd-Q names the file once; discard lets it go.
func TestTabsAResultsCloseAsksForItsOnlyUnsavedView(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-2", "a.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	b := w.tabs["b.go"]
	b.ed.ReplaceText(0, 0, "x")
	s.settle()
	if w.fileTab(b) != nil {
		t.Fatal("an excerpt's edit made a file tab")
	}
	if w.MayClose() { // cmd-Q: b.go named once
		t.Fatal("cmd-Q with b.go unsaved closed")
	}
	if p := w.ModalText(); p != "Save changes before quitting?\nb.go: unsaved" {
		t.Fatalf("cmd-Q: %q", p)
	}
	s.press(port.KeyEscape, 0)
	if w.Focus() != "results" {
		t.Fatalf("esc at cmd-Q's prompt: the keys went to %q", w.Focus())
	}
	s.key("cmd-W")
	s.settle()
	if p := w.ModalText(); !strings.Contains(p, "b.go: unsaved") || w.Multibuffer() == nil {
		t.Fatalf("results close: prompt %q", p)
	}
	s.press(port.KeyEscape, 0)
	if w.ModalText() != "" || w.Multibuffer() == nil || !b.doc.Modified() || w.Focus() != "results" {
		t.Fatalf("esc closed something, or the keys left the results: %q", w.Focus())
	}
	// with b.go a tab too: the results close at once
	s.open("b.go")
	if !w.switchTo(s.h, paneRight, w.sides[paneRight].tabs[1]) {
		t.Fatal("switch")
	}
	s.key("cmd-W")
	s.settle()
	if w.ModalText() != "" || w.Multibuffer() != nil || w.tabs["b.go"] != b || !b.doc.Modified() || w.Focus() != "review" {
		t.Fatalf("results with b.go in a tab: prompt %q, results %v", w.ModalText(), w.Multibuffer() != nil)
	}
	// discard: the only view goes, and the text with it
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-2", "a.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.open("a.go")
	if err := w.CloseFile(s.h, "b.go"); err != nil || w.tabs["b.go"] != b {
		t.Fatalf("b.go's tab with its text in the results: %v", err)
	}
	w.switchTo(s.h, paneRight, w.sides[paneRight].tabs[1])
	s.key("cmd-W")
	s.settle()
	w.chooseClose(ChooseDiscardAll)
	s.settle()
	s.settle()
	if w.ModalText() != "" || w.Multibuffer() != nil || w.tabs["b.go"] != nil {
		t.Fatalf("discard: prompt %q, results %v, b.go %v", w.ModalText(), w.Multibuffer() != nil, w.tabs["b.go"] != nil)
	}
}

// 5: a comment key in a results tab acts only on lines that tab's last
// frame painted: none before its first frame, nor after it is shown again
// before a frame; after a frame, the painted lines; an agent's edit of
// those lines since refuses.
func TestTabsACommentKeyIsPerView(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta", "gamma")
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	for w.listResults() == nil || w.inp != nil { // landed and the box closed, no frame yet
		s.w.runJobs(s.h)
	}
	s.key("cmd-K")
	if w.comp != nil {
		t.Fatalf("cmd-K before the results' first frame opened a box on %s %q (focus %s)", w.comp.tab.path, w.comp.sel.Quote, w.Focus())
	}
	s.settle()
	if err := w.MultibufferGoTo(s.h, "alpha"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.key("cmd-K")
	if w.comp == nil || !strings.Contains(w.comp.sel.Quote, "alpha beta") {
		t.Fatalf("cmd-K on painted lines: %q", w.Message())
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	// another results tab, then back to beta's with no frame between
	s.searchFor("gamma")
	s.key("cmd-shift-[")
	s.key("cmd-K")
	if w.comp != nil {
		t.Fatal("cmd-K in a tab shown again before a frame opened a box")
	}
	if err := w.MultibufferGoTo(s.h, "alpha"); err != nil { // the refusal held the keys (R84): a place put ends it
		t.Fatal(err)
	}
	s.frame()
	s.key("cmd-K")
	if w.comp == nil {
		t.Fatalf("cmd-K after the frame: %q", w.Message())
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	// an agent edits the caret's line, no frame: refused
	buf := w.tabs["a.go"].doc.Buf
	cur := buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: 0, End: 0, Text: "agent "})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: view.Agent, Base: cur.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s.key("cmd-K")
	if w.comp != nil || !strings.Contains(w.Message(), "try again") {
		t.Fatalf("cmd-K after an agent's edit of the lines: box %v, %q", w.comp != nil, w.Message())
	}
}

// The person's enter from an excerpt opens the file's tab in the left side
// at the excerpt's caret; back returns to the same results tab, its caret
// as it was.
func TestTabsAEnterThenBack(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta")
	s.searchFor("beta")
	if err := w.MultibufferGoTo(s.h, "one"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	res := w.sides[paneRight].cur
	_, ed := w.listResults().list.Focused()
	at := ed.Selections().Main()
	if !w.Run(s.h, CmdMbEnter) {
		t.Fatal("no enter")
	}
	s.settle()
	if w.Focus() != "file" || w.cur.path != "b.go" || w.cur.ed.Selections().Main() != at || w.fileTab(w.cur) == nil {
		t.Fatalf("enter: focus %q, file %s, caret %+v want %+v", w.Focus(), w.cur.path, w.cur.ed.Selections().Main(), at)
	}
	s.key("ctrl-minus")
	s.settle()
	if w.Focus() != "results" || w.sides[paneRight].cur != res {
		t.Fatalf("back: focus %q", w.Focus())
	}
	if _, ed2 := w.listResults().list.Focused(); ed2 == nil || ed2.Selections().Main() != at {
		t.Fatal("back: the results' caret moved")
	}
}

// Narrow: one side at a time, the focused one; its strip with it.
func TestTabsANarrowOneSideAtATime(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta")
	s.searchFor("beta")
	s.size = port.Point{X: 200, Y: 600}
	s.frame()
	if visible(w.fileRect()) || !visible(w.reviewRect()) || len(w.lay.strips[paneRight].tabStrip.Tabs) == 0 {
		t.Fatalf("narrow, results focused: file %v review %v", w.fileRect(), w.reviewRect())
	}
	s.key("cmd-alt-\\")
	s.frame()
	if !visible(w.fileRect()) || visible(w.reviewRect()) || w.Focus() != "file" {
		t.Fatal("narrow, cmd-alt-\\: not the file side alone")
	}
	for i := range 12 { // many tabs, narrow: arrows, no panic
		q := strings.Repeat("q", i+1)
		f.res[q] = hits(false, false, "a.go:1", "b.go:1")
		s.searchFor(q)
	}
	s.frame()
	if l := w.lay.strips[paneRight].tabStrip; len(l.Tabs) == 0 || l.Prev.W == 0 {
		t.Fatalf("12 results narrow: %+v", l)
	}
	if n, last := w.Panics(); n > 0 {
		t.Fatal(last)
	}
}

// The second way in: Show (dt show) with no title is the one "Excerpts"
// tab, replaced by the next such Show (R62); with a title, its own tab.
func TestTabsAShowTitles(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	show := func(title string, refs ...string) {
		t.Helper()
		var rs []wire.Ref
		for _, r := range refs {
			rs = append(rs, ref(t, r))
		}
		if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: rs, Title: title}); err != nil {
			t.Fatal(err)
		}
		x.s.settle()
	}
	w := x.l.W
	show("", "pkg/b.go:1", "pkg/c.go:1")
	show("", "pkg/b.go:2", "pkg/c.go:2")
	show("refs of X", "pkg/d.go:1", "pkg/c.go:3")
	if got := sideTitles(w, paneRight); got != "Review Results refs of X" || w.Focus() != "results" {
		t.Fatalf("right side: %q, focus %q", got, w.Focus())
	}
	w.switchTo(x.s.h, paneRight, w.sides[paneRight].tabs[1])
	if d := w.MultibufferDump(); !strings.Contains(d, "b line 2") || strings.Contains(d, "b line 1") {
		t.Fatalf("the untitled Show did not replace its tab:\n%s", d)
	}
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowReview}); err != nil {
		t.Fatal(err)
	}
	if w.Focus() != "review" {
		t.Fatalf("dt review: %q", w.Focus())
	}
}

// The right strip by the pointer: a press on a tab shows it, its × closes
// results, the review's × says its sentence; and the standard axes while a
// results tab is shown: reload, focus loss, undo, a wheel on the strip.
func TestTabsARightStripAndEventsOverResults(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta", "gamma")
	s.searchFor("beta")
	s.searchFor("gamma")
	s.frame()
	sl := &w.lay.strips[paneRight]
	piece := func(title string) view.TabPlaced {
		for _, p := range sl.tabStrip.Tabs {
			if v := sl.tabsOf[p.Of]; v.kind == kindReview && title == reviewTabName || v.kind == kindResults && v.res.title == title {
				return p
			}
		}
		t.Fatalf("no tab %q painted", title)
		return view.TabPlaced{}
	}
	at := func(p view.Piece) port.Point {
		return port.Point{X: sl.tabs.Min.X + p.X + p.W/2, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}
	}
	s.click(at(piece("beta").Name), 1)
	s.frame()
	if w.listResults() == nil || w.listResults().title != "beta" || w.Focus() != "results" {
		t.Fatalf("a press on beta's tab: %q", w.Focus())
	}
	s.w.Event(s.h, port.ScrollEvent{Pos: at(piece("gamma").Name), Delta: port.Point{Y: 200}})
	s.click(at(piece(reviewTabName).Close), 1)
	s.frame()
	// changed (tabs-d, promise 4): the review's × closes it like any tab; cmd-alt-R brings it back, last in the strip
	if w.reviewTab() != nil || w.ModalText() != "" {
		t.Fatalf("the review's ×: %q", w.Message())
	}
	s.key("cmd-alt-R")
	s.frame()
	if w.whereIs(w.reviewTab()) != paneRight || w.Focus() != "review" {
		t.Fatalf("cmd-alt-R after the review's ×: %q", w.Focus())
	}
	s.click(at(piece("gamma").Close), 1)
	s.frame()
	if got := sideTitles(w, paneRight); got != "beta Review" {
		t.Fatalf("gamma's ×: %q", got)
	}
	// reload, focus loss, undo, with beta shown
	s.w.switchTo(s.h, paneRight, w.sides[paneRight].tabs[0])
	s.key("ctrl-alt-L")
	s.settle()
	if w.listResults() == nil || w.listResults().title != "beta" || w.Focus() != "results" {
		t.Fatalf("cmd-R over results: %q", w.Focus())
	}
	s.w.Event(s.h, port.FocusEvent{Focused: false})
	if w.CaretIn() != "none" {
		t.Fatalf("window blurred: caret in %q", w.CaretIn())
	}
	s.w.Event(s.h, port.FocusEvent{Focused: true})
	if w.CaretIn() != "results" {
		t.Fatalf("window back: caret in %q", w.CaretIn())
	}
	if err := w.MultibufferGoTo(s.h, "one"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.typ("Z")
	b := w.tabs["b.go"].doc
	if !strings.Contains(b.Buf.Snapshot().Text().String(), "Zone") {
		t.Fatalf("typed in the results: %q", b.Buf.Snapshot().Text().String())
	}
	s.chord('z', 0)
	s.frame()
	s.chord('z', 0)
	s.settle()
	if strings.Contains(b.Buf.Snapshot().Text().String(), "Zone") {
		t.Fatalf("undo in the results: %q", b.Buf.Snapshot().Text().String())
	}
	if n, last := w.Panics(); n > 0 {
		t.Fatal(last)
	}
}

// A comment box open in one results tab does not follow into another that
// shows the same lines: switching parks it as a draft.
func TestTabsACommentBoxStaysInItsView(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta", "gamma")
	s.searchFor("beta")
	s.searchFor("gamma")
	s.key("cmd-shift-[")
	s.frame()
	if err := w.MultibufferGoTo(s.h, "alpha"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.key("cmd-K")
	if w.comp == nil {
		t.Fatalf("no box: %q", w.Message())
	}
	s.typ("why")
	s.key("cmd-shift-]")
	s.frame()
	if w.comp != nil || w.listResults().title != "gamma" || w.Summary().Drafts != 1 {
		t.Fatalf("the box followed into gamma: box %v, drafts %d", w.comp != nil, w.Summary().Drafts)
	}
}

// Fix round 1: results are one tab per who asked and what. A lookup of a
// name refreshes its own tab, never a search's of the same word; back
// across that refresh lands where it was asked.
func TestTabsALookupRefreshAndBack(t *testing.T) {
	r := newDefRigOf(t, landFiles())
	for range 2 {
		r.w.setFocus(r.h, paneLeft)
		r.frame()
		r.press(r.point("Helper"), port.ModCmd)
		r.ask().answer <- several()
		r.settle()
	}
	if got := sideTitles(r.w, paneRight); got != "Review Helper" || r.w.Focus() != "results" {
		t.Fatalf("a lookup twice: %q, focus %q", got, r.w.Focus())
	}
	for range 3 {
		r.w.navStep(r.h, false)
		r.settle()
	}
	if r.w.Focus() != "file" || r.w.cur.path != "a.go" {
		t.Fatalf("back across the refresh: %q, %s", r.w.Focus(), r.w.cur.path)
	}
	if n, last := r.w.Panics(); n > 0 {
		t.Fatal(last)
	}
}

// Fix round 1: Show from two programs with the same title, and with none,
// are tabs of their own; the same program and title refocuses.
func TestTabsAShowIdentityByProgram(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	w := x.l.W
	show := func(program, title string, refs ...string) {
		t.Helper()
		var rs []wire.Ref
		for _, r := range refs {
			rs = append(rs, ref(t, r))
		}
		if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: rs, Title: title, From: wire.Origin{Program: program}}); err != nil {
			t.Fatal(err)
		}
		x.s.settle()
	}
	show("dt show", "", "pkg/b.go:1", "pkg/c.go:1")
	show("agent", "", "pkg/b.go:2", "pkg/c.go:2")
	show("search", "Results", "pkg/b.go:3", "pkg/c.go:3")
	show("dt show", "", "pkg/b.go:4", "pkg/c.go:4")
	if got := sideTitles(w, paneRight); got != "Review Results Results Results" || w.sides[paneRight].cur != w.sides[paneRight].tabs[1] {
		t.Fatalf("right side: %q", got)
	}
	if d := w.MultibufferDump(); !strings.Contains(d, "b line 4") {
		t.Fatalf("dt show again did not refresh its own tab:\n%s", d)
	}
}

// Fix round 1: the person's own edit of every shape in the file tab, then
// cmd-K in the results, with and without a frame between: the box, on the
// line as it is now. (Agent edits still refuse: TestTabsACommentKeyIsPerView.)
func TestTabsAOwnEditsOfEveryShapeThenCmdK(t *testing.T) {
	shapes := []struct {
		name  string
		edit  func(s *surface)
		quote string
	}{
		{"split", func(s *surface) { s.w.cur.ed.SelectRange(s.h, 5, 5); s.press(port.KeyEnter, 0) }, "alpha"},
		{"redo", func(s *surface) {
			s.w.cur.ed.SelectRange(s.h, 0, 0)
			s.typ("x")
			s.frame()
			s.chord('z', 0)
			s.frame()
			s.chord('z', port.ModShift)
		}, "xalpha beta"},
		{"paste", func(s *surface) {
			s.w.cur.ed.SelectRange(s.h, 0, 0)
			s.w.Event(s.h, port.PasteEvent{Text: "P"})
		}, "Palpha beta"},
		{"cursors", func(s *surface) {
			s.w.cur.ed.SelectRange(s.h, 0, 0)
			s.press(port.KeyDown, port.ModCmd|port.ModAlt)
			s.typ("M")
		}, "Malpha beta"},
	}
	for _, sh := range shapes {
		for _, framed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s framed %v", sh.name, framed), func(t *testing.T) {
				revOwnEditThenCommentInResults(t, func(s *surface) {
					sh.edit(s)
					if framed {
						s.frame()
					}
				}, sh.quote, 1)
			})
		}
	}
}

// Fix round 1: cmd-Q's prompt is where it can be seen at every width, with
// the keys in either side, and esc gives the keys back where they were.
func TestTabsAQuitPromptAtEveryWidth(t *testing.T) {
	for _, width := range []float32{200, 320, 1100} {
		for _, keysIn := range []string{"file", "review", "results"} {
			t.Run(fmt.Sprintf("%v %s", width, keysIn), func(t *testing.T) {
				w, s, f := newSearch(t)
				f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
				s.searchFor("beta")
				w.cur.ed.ReplaceText(0, 0, "Z")
				switch keysIn {
				case "file":
					s.key("cmd-alt-\\")
				case "review":
					s.key("cmd-alt-R")
				}
				s.size = port.Point{X: width, Y: 600}
				s.frame()
				if w.MayClose() || w.Focus() != "close" && w.ModalText() == "" {
					t.Fatal("cmd-Q with a.go unsaved: no prompt")
				}
				s.frame()
				if _, ok := w.ModalButton(1); !ok {
					t.Fatalf("the prompt is not on the screen (file %v, list %v)", w.fileRect(), w.reviewRect())
				}
				s.press(port.KeyEscape, 0)
				s.frame()
				if w.ModalText() != "" || w.Focus() != keysIn || w.CaretIn() != keysIn {
					t.Fatalf("esc: keys in %q (caret %q), were in %s", w.Focus(), w.CaretIn(), keysIn)
				}
			})
		}
	}
}

// The rebase onto the pointer shapes: on the right side's strip each tab,
// each ×, the review's × (it answers with its sentence) and an arrow that
// steps are hands; an arrow that cannot step and the strip's empty end are
// arrows.
func TestTabsARightStripPointerShapes(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta", "gamma")
	s.searchFor("beta")
	s.searchFor("gamma")
	s.frame()
	sl := &w.lay.strips[paneRight]
	mid := sl.tabs.Min.Y + sl.tabs.Dy()/2
	if len(sl.tabStrip.Tabs) != 3 {
		t.Fatalf("premise: %d tabs on the right strip", len(sl.tabStrip.Tabs))
	}
	for _, tb := range sl.tabStrip.Tabs {
		s.hover(port.Point{X: sl.tabs.Min.X + tb.Name.X + tb.Name.W/2, Y: mid})
		s.wantShape("over a right tab", hand)
		s.hover(port.Point{X: sl.tabs.Min.X + tb.Close.X + tb.Close.W/2, Y: mid})
		s.wantShape("over a right tab's ×", hand)
	}
	last := sl.tabStrip.Tabs[len(sl.tabStrip.Tabs)-1].Box
	if end := sl.tabs.Min.X + last.X + last.W + 10; end < sl.tabs.Max.X {
		s.hover(port.Point{X: end, Y: mid})
		s.wantShape("over the right strip's empty end", arrow)
	}
	// narrow, many tabs: the arrows
	for i := range 8 {
		q := strings.Repeat("r", i+1)
		f.res[q] = hits(false, false, "a.go:1", "b.go:1")
		s.searchFor(q)
	}
	s.size = port.Point{X: 200, Y: 600}
	s.frame()
	sl = &w.lay.strips[paneRight]
	mid = sl.tabs.Min.Y + sl.tabs.Dy()/2
	for _, a := range []view.Arrow{sl.tabStrip.Prev, sl.tabStrip.Next} {
		if a.W == 0 {
			t.Fatal("premise: no arrows on a narrow strip of 11 tabs")
		}
		s.hover(port.Point{X: sl.tabs.Min.X + a.X + a.W/2, Y: mid})
		want := arrow
		if a.On {
			want = hand
		}
		s.wantShape(fmt.Sprintf("over an arrow (on %v)", a.On), want)
	}
}

// Fix round 2: a reload is the disk's, not the person's: after a frame it
// is painted and cmd-K comments on it, in either view; one undo takes the
// reload back, and that undo is the person's (cmd-K with no frame after it
// comments, on the text as it is).
func TestTabsAReloadThenFrameAndUndo(t *testing.T) {
	for _, inResults := range []bool{false, true} {
		t.Run(fmt.Sprint("results ", inResults), func(t *testing.T) {
			w, s, f, root := newSearchRoot(t, map[string]string{"a.go": searchA, "b.go": "beta one\nbeta two\n"})
			d := w.tabs["a.go"].doc
			goTo := func() {
				if inResults {
					if err := w.MultibufferGoTo(s.h, "alpha"); err != nil {
						t.Fatal(err)
					}
				} else {
					w.Run(s.h, CmdFilePane)
					w.cur.ed.SelectRange(s.h, 3, 3)
				}
			}
			f.res["beta"] = hits(false, false, "a.go:1", "a.go:2", "b.go:1")
			s.searchFor("beta")
			goTo()
			s.frame()
			disk := "alpha EVIL\ngamma beta\nbeta delta\n"
			if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(disk), 0o644); err != nil {
				t.Fatal(err)
			}
			if !d.Reload() {
				t.Fatal("the reload did not start")
			}
			d.WaitSave()
			s.settle()
			if d.Buf.Snapshot().Text().String() != disk {
				t.Skip("merged in before the reload")
			}
			goTo()
			s.frame()
			s.key("cmd-K")
			if w.comp == nil || !strings.Contains(w.comp.sel.Quote, "EVIL") {
				t.Fatalf("after a frame the reloaded line is seen: box %v, %q", w.comp != nil, w.Message())
			}
			s.press(port.KeyEscape, 0)
			s.frame()
			s.chord('z', 0)
			s.frame()       // the change shown: the press after makes it
			s.chord('z', 0) // a view's undo may go there first (R52)
			if got := d.Buf.Snapshot().Text().String(); got != searchA {
				t.Fatalf("undo of the reload: %q", got)
			}
			goTo()
			s.key("cmd-K")
			if w.comp == nil || !strings.Contains(w.comp.sel.Quote, "alpha beta") {
				t.Fatalf("cmd-K after his own undo, no frame: box %v, %q", w.comp != nil, w.Message())
			}
		})
	}
}

// With job B: a results tab's folds live as long as it does, across a
// switch away and an identical search that refreshes it. (A lookup asked
// again is a fresh list, shown whole: TestSeveralDefinitionsAgain.)
func TestTabsAFoldsLiveWithTheTab(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta", "gamma")
	s.searchFor("beta")
	s.frame()
	hs := w.listResults().m.Heads()
	if len(hs) == 0 {
		t.Fatal("premise: no heads in the results")
	}
	key := hs[0].Key
	w.listResults().m.SetFolds(true, hs[0].ID)
	s.frame()
	s.searchFor("gamma")
	s.searchFor("beta")
	s.frame()
	if w.listResults().title != "beta" || !w.listResults().m.Folded(key) || len(w.results()) != 2 {
		t.Fatalf("after another search and the same again: tab %q, %s folded %v", w.listResults().title, key, w.listResults().m.Folded(key))
	}
}
