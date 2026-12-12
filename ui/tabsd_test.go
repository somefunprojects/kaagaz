package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Everything is a tab, job D: free sides. A test or more per promise of
// the brief, with its attacks.

// views is the editors that show path in each side (nil: none).
func views(w *Workspace, path string) [2]*view.Editor {
	var out [2]*view.Editor
	for p := range w.sides {
		if v := w.viewIn(w.tabs[path], paneID(p)); v != nil {
			out[p] = v.ed
		}
	}
	return out
}

// agentTypes inserts text at the start of line 0 of doc as the agent.
func agentTypes(t *testing.T, doc *view.Document, text string) {
	t.Helper()
	snap := doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// 1: any tab moves to either side, as it is; held, it never loses a tab or
// makes a third side.
func TestTabsDMoveAnyTab(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta")
	s.searchFor("beta")
	s.key("cmd-alt-R")
	if w.Focus() != "review" {
		t.Fatalf("focus %q", w.Focus())
	}
	s.key("ctrl-cmd-left") // the review to the first side
	s.frame()
	if got := sideTitles(w, paneLeft); got != "a.go Review" || sideTitles(w, paneRight) != "beta" || w.Focus() != "review" {
		t.Fatalf("review moved left: %q | %q, focus %q", got, sideTitles(w, paneRight), w.Focus())
	}
	if !visible(w.reviewRect()) || w.reviewRect().Min.X != 0 || w.fileRect().Dx() != 0 {
		t.Fatalf("the review is painted left: review %v file %v", w.reviewRect(), w.fileRect())
	}
	s.key("cmd-alt-\\") // the results
	s.key("ctrl-cmd-left")
	s.frame()
	if got := sideTitles(w, paneLeft); got != "a.go Review beta" || w.twoSides() || w.Focus() != "results" {
		t.Fatalf("the last tab moved out: %q, two sides %v", got, w.twoSides())
	}
	if w.lay.divider.Dx() != 0 {
		t.Fatalf("one side has no divider: %v", w.lay.divider)
	}
	s.key("cmd-alt-\\")
	if !strings.HasPrefix(w.Message(), "No other pane") {
		t.Fatalf("cmd-alt-\\ with one side: %q", w.Message())
	}
	a := w.tabs["a.go"]
	s.key("cmd-shift-[") // the review
	s.key("cmd-shift-[") // a.go
	if w.Focus() != "file" {
		t.Fatalf("focus %q", w.Focus())
	}
	a.ed.SelectRange(s.h, 6, 10)
	ed := a.ed
	for range 7 { // held: right, never a third side, never a tab lost
		s.key("ctrl-cmd-right")
	}
	if got := sideTitles(w, paneRight); got != "a.go" || sideTitles(w, paneLeft) != "Review beta" {
		t.Fatalf("held ctrl-cmd-right: %q | %q", sideTitles(w, paneLeft), got)
	}
	if v := w.viewIn(a, paneRight); v == nil || v.ed != ed || ed.Selections().Main().Anchor != 6 || ed.Selections().Main().Head != 10 || w.Focus() != "file" {
		t.Fatal("moving is not a close: the same view, its selection, the keys")
	}
	for range 7 {
		s.key("ctrl-cmd-left")
	}
	if got := sideTitles(w, paneLeft); got != "Review beta a.go" || w.twoSides() { // a moved tab goes last
		t.Fatalf("held ctrl-cmd-left: %q", got)
	}
	for range 3 {
		s.key("ctrl-cmd-right")
		s.key("ctrl-cmd-left")
	}
	if got := sideTitles(w, paneLeft); got != "Review beta a.go" || w.twoSides() || w.ModalText() != "" {
		t.Fatalf("back and forth: %q", got)
	}
	s.settle()
}

// 2: cmd-\ shows a file in the other side too: one buffer, two views,
// edits in either in both at the next frame, each its own caret; undo from
// the other view takes the latest edit back and moves that view's caret.
func TestTabsDSplitOneBufferTwoViews(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000} // room for two 80 columns: side by side
	s.frame()
	s.key("cmd-alt-R")
	s.key("ctrl-cmd-left") // the review in the first side, beside a.go
	s.key("cmd-shift-[")   // a.go, keys
	if w.Focus() != "file" || w.cur.path != "a.go" {
		t.Fatalf("focus %q", w.Focus())
	}
	s.key("cmd-\\")
	vs := views(w, "a.go")
	if vs[0] == nil || vs[1] == nil || vs[0] == vs[1] || w.kside != paneRight || w.Focus() != "file" {
		t.Fatalf("split: views %v, keys in %d", vs, w.kside)
	}
	s.frame()
	if w.fileRect().Min.X == 0 || !visible(w.lay.body[paneLeft]) {
		t.Fatalf("the second view is the file shown with the keys, right: %v", w.fileRect())
	}
	s.key("cmd-\\") // again: the other side has it: the keys go there, no third view
	if w.kside != paneLeft || views(w, "a.go") != vs {
		t.Fatal("cmd-\\ with a view there: the keys there")
	}
	s.key("cmd-\\")
	vs[1].SelectRange(s.h, 0, 0)
	s.typeText("X")
	s.frame()
	if vs[0].Text() != vs[1].Text() || !strings.HasPrefix(vs[0].Text(), "Xalpha") {
		t.Fatalf("one buffer: %.10q %.10q", vs[0].Text(), vs[1].Text())
	}
	vs[0].SelectRange(s.h, 12, 12)
	if vs[1].Selections().Main().Head != 1 {
		t.Fatalf("carets are per view: %d", vs[1].Selections().Main().Head)
	}
	// undo from the first view: the X goes, the first view's caret to it
	s.click(port.Point{X: w.lay.body[paneLeft].Min.X + 300, Y: w.lay.body[paneLeft].Min.Y + 5}, 1)
	if w.kside != paneLeft || w.cur.ed != vs[0] {
		t.Fatalf("a press on the side with no role gives it the keys: %d", w.kside)
	}
	s.key("cmd-Z")
	s.frame()
	if strings.HasPrefix(vs[0].Text(), "X") || vs[0].Selections().Main().Head > 1 {
		t.Fatalf("undo from the other view: %.10q caret %d (%q)", vs[0].Text(), vs[0].Selections().Main().Head, w.Message())
	}
	// close one of two views of unsaved text: silent; the last asks
	s.typeText("Y")
	s.key("cmd-W")
	if w.ModalText() != "" || views(w, "a.go")[0] != nil || views(w, "a.go")[1] != vs[1] || w.tabs["a.go"].ed != vs[1] {
		t.Fatalf("one of two views: %q", w.ModalText())
	}
	if w.Focus() != "review" {
		t.Fatalf("the side shows its neighbour: %q", w.Focus())
	}
	s.key("cmd-alt-\\")
	s.open("b.go") // a.go is not the only file then
	s.key("cmd-shift-[")
	if w.cur.path != "a.go" {
		t.Fatalf("shown %s", w.cur.path)
	}
	s.key("cmd-W")
	if !strings.Contains(w.ModalText(), "a.go: unsaved") {
		t.Fatalf("the last view of unsaved text asks: %q", w.ModalText())
	}
	s.key("escape")
	s.settle()
}

// 2: at most one view of a file per side; moving a view to the side that
// shows the file shows that one.
func TestTabsDOneViewPerSide(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-\\") // a.go, second view right
	vs := views(w, "a.go")
	s.key("ctrl-cmd-left")
	if got := views(w, "a.go"); got[0] != vs[0] || got[1] != nil || w.kside != paneLeft || w.cur.ed != vs[0] {
		t.Fatalf("moved onto its own file: %v", got)
	}
	if got := sideTitles(w, paneRight); got != "Review" {
		t.Fatalf("right: %q", got)
	}
}

// 6 (R84 per view): the person's own edit in one view counts as seen in
// the other; an agent's edit refuses in each view until it has painted.
func TestTabsDCommentPerView(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-\\")
	vs := views(w, "a.go")
	d := w.tabs["a.go"].doc
	vs[0].SelectRange(s.h, 2, 2)
	vs[1].SelectRange(s.h, 2, 2)
	s.frame()
	agentTypes(t, d, "agent ")
	w.Run(s.h, CmdComment)
	if w.comp != nil || !strings.Contains(w.Message(), "try again") {
		t.Fatalf("agent edit, no frame: %q", w.Message())
	}
	s.frame()
	w.setFocus(s.h, paneLeft) // a pane key ends the refusal's hold
	w.Run(s.h, CmdComment)
	if w.comp == nil {
		t.Fatalf("painted: %q", w.Message())
	}
	if w.comp.ed != nil && w.comp.tab.ed != vs[1] {
		t.Fatal("the box is in the view the key came from")
	}
	w.parkComposer(s.h)
	s.frame()
	// own edit in view 2, cmd-K in view 1 with no frame between
	s.typeText("me ")
	s.click(port.Point{X: w.lay.body[paneLeft].Min.X + 300, Y: w.lay.body[paneLeft].Min.Y + 5}, 1)
	w.Run(s.h, CmdComment)
	if w.comp == nil || w.comp.tab.ed != vs[0] {
		t.Fatalf("own edit in the other view counts as seen: %q", w.Message())
	}
	w.parkComposer(s.h)
	s.settle()
}

// 3: the second side to the right with room for two 80 columns, else below;
// turned by the command; the divider drags both ways.
func TestTabsDOrientation(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-alt-R")
	s.key("cmd-W") // the review closed: one side
	if w.twoSides() || w.Focus() != "file" {
		t.Fatalf("closing the review left %q | %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
	s.size = port.Point{X: 900, Y: 1000} // 8 px a column: 2x80 columns do not fit in 900
	s.frame()
	s.key("cmd-alt-R")
	s.frame()
	if !w.bottom || w.reviewRect().Min.Y <= w.fileRect().Min.Y || w.reviewRect().Min.X != 0 {
		t.Fatalf("narrow: below: %v %v", w.fileRect(), w.reviewRect())
	}
	s.key("cmd-alt-shift-\\")
	s.frame()
	if w.bottom || w.reviewRect().Min.X <= w.fileRect().Min.X {
		t.Fatalf("turned: %v %v", w.fileRect(), w.reviewRect())
	}
	s.key("cmd-alt-shift-\\")
	s.frame()
	d := w.lay.divider
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 50, Y: d.Min.Y}, Clicks: 1, Button: port.ButtonPrimary})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: 50, Y: w.lay.hint.Min.Y * 0.3}, Button: port.ButtonPrimary})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 50, Y: w.lay.hint.Min.Y * 0.3}, Button: port.ButtonPrimary})
	if w.split < 0.29 || w.split > 0.31 {
		t.Fatalf("the bar drags: share %v", w.split)
	}
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-alt-R")
	s.key("cmd-W")
	s.key("cmd-alt-R")
	if w.bottom {
		t.Fatal("wide: to the right")
	}
	s.size = port.Point{X: 200, Y: 1000} // below 320: one side at a time
	s.frame()
	if visible(w.fileRect()) && visible(w.reviewRect()) {
		t.Fatal("narrow: one side at a time")
	}
}

// 4: the review closes like any tab and comes back as it was, where it was.
func TestTabsDReviewClosesAndComesBack(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-alt-R")
	l := w.rv.code.list
	s.key("ctrl-cmd-left") // the review in the first side
	s.key("ctrl-cmd-right")
	s.key("ctrl-cmd-left")
	if w.whereIs(w.reviewTab()) != paneLeft {
		t.Fatalf("review in %v", w.whereIs(w.reviewTab()))
	}
	s.key("cmd-W")
	if w.reviewTab() != nil || w.ModalText() != "" || w.Focus() != "file" {
		t.Fatalf("cmd-W on the review: %q %q", w.Message(), w.Focus())
	}
	s.frame()
	s.key("cmd-alt-R")
	if v := w.reviewTab(); v == nil || w.whereIs(v) != paneLeft || w.rv.code.list != l || w.Focus() != "review" {
		t.Fatalf("cmd-alt-R: %v", w.Focus())
	}
	s.key("ctrl-cmd-right")
	s.key("cmd-W")
	if w.twoSides() {
		t.Fatal("the review's side went with it")
	}
	s.key("cmd-alt-R") // its side is gone: the second side, made
	if v := w.reviewTab(); v == nil || w.whereIs(v) != paneRight {
		t.Fatal("cmd-alt-R with its side gone")
	}
	s.settle()
}

// 7: the sides as a session keeps them, and put back.
func TestTabsDSessionState(t *testing.T) {
	w, s, _ := newSearch(t)
	s.open("b.go")
	s.key("cmd-\\") // b.go in both sides
	s.key("cmd-alt-shift-\\")
	w.split = 0.3
	got := w.TabsState()
	if len(got) != 2 || len(got[1].Tabs) != 1 || got[1].Tabs[0].Path != "b.go" || got[1].Active != 0 || w.KeysSide() != 1 {
		t.Fatalf("state: %+v keys %d", got, w.KeysSide())
	}
	if l := w.LayoutState(); l.Share != 0.3 || l.ReviewSide != 1 || l.Bottom != w.bottom {
		t.Fatalf("layout: %+v", l)
	}
	// put back in a fresh workspace: a.go and b.go first, b.go also second
	w2, s2, _ := newSearch(t)
	s2.open("b.go")
	s2.key("cmd-alt-R")
	s2.key("ctrl-cmd-left") // everything in one side
	w2.PutSides([]string{"a.go", "b.go"}, got[1], SidesLayout{Bottom: true, Share: 0.3, ReviewSide: 0})
	if vs := views(w2, "b.go"); vs[0] == nil || vs[1] == nil || !w2.bottom || w2.split != 0.3 || w2.whereIs(w2.reviewTab()) != paneLeft {
		t.Fatalf("put back: %q | %q bottom %v", sideTitles(w2, paneLeft), sideTitles(w2, paneRight), w2.bottom)
	}
}

// 6: a reload (the disk's text) makes lines "changed since painted" in the
// other view too: cmd-K there refuses until a frame.
func TestTabsDReloadRefusesInTheOtherView(t *testing.T) {
	w, s, _, root := newSearchRoot(t, map[string]string{"a.go": searchA, "b.go": "beta one\n"})
	s.key("cmd-\\")
	vs := views(w, "a.go")
	vs[1].SelectRange(s.h, 2, 2)
	s.frame()
	d := w.tabs["a.go"].doc
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("alpha EVIL\ngamma beta\nbeta delta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !d.Reload() {
		t.Fatal("no reload")
	}
	d.WaitSave()
	w.Run(s.h, CmdComment)
	if w.comp != nil || !strings.Contains(w.Message(), "try again") {
		t.Fatalf("cmd-K on reloaded lines not painted in this view: %q", w.Message())
	}
	s.frame()
	w.setFocus(s.h, paneLeft)
	w.Run(s.h, CmdComment)
	if w.comp == nil || !strings.Contains(w.comp.sel.Quote, "EVIL") {
		t.Fatalf("painted: the current text: %q", w.Message())
	}
	w.parkComposer(s.h)
	s.settle()
}

// 4: comments go to the harness while the review's tab is closed.
func TestTabsDSendWithTheReviewClosed(t *testing.T) {
	l, _ := newLoop(t)
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	w := l.W
	s.settle()
	s.key("cmd-alt-R")
	s.key("cmd-W")
	if w.reviewTab() != nil {
		t.Fatal("the review did not close")
	}
	s.frame()
	if err := s.driver().GoTo("func Dist"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	w.Run(s.h, CmdComment)
	s.typeText("while closed")
	s.press(port.KeyEnter, 0)
	before := w.Summary()
	w.Run(s.h, CmdSend)
	s.settle()
	if after := w.Summary(); after.Batches != before.Batches+1 || after.Drafts != 0 {
		t.Fatalf("send with the review closed: %+v -> %+v (%q)", before, after, w.Message())
	}
	s.key("cmd-alt-R")
	s.settle()
	if w.whereIs(w.reviewTab()) != paneRight || w.Focus() != "review" {
		t.Fatalf("back: %q", w.Focus())
	}
}

// Narrow (R78) with a file in both sides: one side at a time, the one with
// the keys; a host's Open shows the file where the keys are.
func TestTabsDNarrowAndHostOpen(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-\\")
	s.size = port.Point{X: 220, Y: 1000}
	s.frame()
	if visible(w.lay.body[paneLeft]) || !visible(w.lay.body[paneRight]) {
		t.Fatalf("narrow: %v %v", w.lay.body[paneLeft], w.lay.body[paneRight])
	}
	s.key("cmd-alt-\\")
	s.frame()
	if !visible(w.lay.body[paneLeft]) || visible(w.lay.body[paneRight]) {
		t.Fatal("narrow: the other side with the keys")
	}
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-alt-\\") // keys right (a.go's second view)
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.whereIs(w.fileTab(w.tabs["b.go"])) != paneRight || w.cur.path != "b.go" || w.kside != paneRight {
		t.Fatalf("a host's Open with the keys right: %q | %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
	if err := w.Open(s.h, "a.go", nil); err != nil { // a view in the side with the keys: that one
		t.Fatal(err)
	}
	s.settle()
	if w.cur.ed != views(w, "a.go")[1] {
		t.Fatal("Open showed the other side's view")
	}
}

// 5: a file in both sides with unsaved text and a comment box open in the
// second view: cmd-Q names it once; the box stays as it was under the
// close modal (R95: Cancel finds everything where it was) and esc then
// keeps it as a draft; Discard all in a tab's close closes every view.
func TestTabsDDiscardEveryView(t *testing.T) {
	w, s, _ := newSearch(t)
	s.open("b.go")
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-shift-[") // a.go
	s.key("cmd-\\")
	vs := views(w, "a.go")
	s.typeText("typed ")
	s.frame()
	w.Run(s.h, CmdComment)
	if w.comp == nil || w.comp.tab.ed != vs[1] {
		t.Fatalf("no box in the second view: %q", w.Message())
	}
	s.typeText("draft words")
	if w.MayClose() || strings.Count(w.ModalText(), "a.go") != 1 {
		t.Fatalf("cmd-Q: %q", w.ModalText())
	}
	if w.comp == nil {
		t.Fatal("the box closed under the modal")
	}
	s.tap("escape") // Cancel (released before the next press; a held escape never leaks into the box)
	s.tap("escape") // the box's esc: kept as a draft
	if w.Summary().Drafts != 1 {
		t.Fatalf("the box's words: %+v", w.Summary())
	}
	s.click(port.Point{X: w.lay.body[paneLeft].Min.X + 300, Y: w.lay.body[paneLeft].Min.Y + 5}, 1)
	s.key("cmd-W") // one of two: silent
	if w.ModalText() != "" {
		t.Fatalf("one of two views asked: %q", w.ModalText())
	}
	s.key("cmd-alt-\\")
	if w.cur.path != "a.go" {
		t.Fatalf("shown %s", w.cur.path)
	}
	s.key("cmd-W")
	if !strings.Contains(w.ModalText(), "a.go: unsaved") {
		t.Fatalf("the last view: %q", w.ModalText())
	}
	s.discardPrompt()
	if w.fileTab(w.tabs["a.go"]) != nil || w.ModalText() != "" {
		t.Fatalf("discard: a.go still a tab: %q | %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
}

// The front's ruling (2026-11-24, replacing its first): a held cmd-W may
// close a tab that landed mid-hold, but its repeats never answer or pass a
// close prompt.
func TestTabsDHeldCloseKey(t *testing.T) {
	w, s, _ := newSearch(t)
	held := func() { w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'W', Mods: port.ModCmd, Repeat: true}) }
	s.open("b.go")
	w.cur.ed.ReplaceText(0, 0, "typed ")
	s.settle()
	s.key("cmd-W")
	for range 6 {
		held()
	}
	if !strings.Contains(w.ModalText(), "b.go: unsaved") || w.tabs["b.go"] == nil || w.fileTab(w.tabs["a.go"]) == nil {
		t.Fatalf("held cmd-W at the prompt: %q", w.ModalText())
	}
	s.key("escape")
	s.settle()
}

// Ruling 1 (front): the review's tab closed stays closed after a restart;
// open, it comes back in its side and its place in the strip.
func TestTabsDReviewKeptAcrossRestart(t *testing.T) {
	w, s, _ := newSearch(t)
	s.open("b.go")
	s.key("cmd-alt-R")
	s.key("ctrl-cmd-left") // the first side: a.go b.go Review
	s.key("cmd-shift-[")   // b.go
	s.key("cmd-shift-[")   // a.go
	s.key("ctrl-cmd-right")
	s.key("ctrl-cmd-left") // a.go last: b.go Review a.go
	if got := sideTitles(w, paneLeft); got != "b.go Review a.go" {
		t.Fatalf("setup: %q", got)
	}
	l := w.LayoutState()
	if l.ReviewClosed || l.ReviewSide != 0 || l.ReviewIndex != 1 {
		t.Fatalf("layout: %+v", l)
	}
	w2, _, _ := newSearch(t)
	s2 := newSurface(t, w2)
	s2.open("b.go")
	w2.touches = 0 // a restart: nothing the person did yet
	w2.PutSides([]string{"b.go", "a.go"}, SideState{Active: -1}, l)
	if got := sideTitles(w2, paneLeft); got != "a.go Review b.go" && got != "b.go Review a.go" {
		t.Fatalf("put back: %q | %q", got, sideTitles(w2, paneRight))
	}
	if w2.filesBefore(paneLeft, w2.reviewTab()) != 1 || w2.twoSides() {
		t.Fatalf("its place: %q", sideTitles(w2, paneLeft))
	}
	s.key("cmd-shift-[") // the review
	s.key("cmd-W")
	if l := w.LayoutState(); !l.ReviewClosed {
		t.Fatalf("closed: %+v", l)
	}
	w3, _, _ := newSearch(t)
	w3.touches = 0
	w3.PutSides([]string{"a.go"}, SideState{Active: -1}, w.LayoutState())
	if w3.reviewTab() != nil || w3.twoSides() {
		t.Fatal("a closed review came back on restart")
	}
}
