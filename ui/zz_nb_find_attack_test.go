package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Attacks on the find fixes (nb-find): each promise of the brief, and what
// touches the same state.

// foldedFind is a multibuffer over b.go and c.go (both say "beta" on line
// 2), c.go folded, the caret in b.go's excerpt, find open on "beta" at
// match 1 of 2.
func foldedFind(t *testing.T) (*Workspace, *surface) {
	t.Helper()
	files := map[string]string{
		"a.go": "alpha\n",
		"b.go": "one\nbeta two\n",
		"c.go": "three\nbeta four\n",
	}
	w, s := newFind(t, files)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:2-2", "c.go:2-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.mbFold(s.h, w.listResults(), true, w.listResults().m.Heads()[1].ID)
	w.setFocus(s.h, paneRight)
	w.listResults().list.FocusItem(paneHost{s.h}, w.listResults().m.Snapshot().Item(1).ID)
	s.frame()
	s.chord('f', 0)
	s.typ("beta")
	s.frame()
	if got := w.FindCount(); got != "1 of 2" {
		t.Fatalf("count %q, want 1 of 2", got)
	}
	return w, s
}

func mbText(w *Workspace, path string) string {
	for _, it := range listItems(w.listResults().m.Snapshot()) {
		if w.listResults().m.PathOf(it.ID) == path && it.Text != nil && it.Text.Doc != nil {
			return it.Text.Doc.Buf.Snapshot().Text().String()
		}
	}
	return ""
}

func listItems(s view.SourceSnapshot) []view.Item {
	var out []view.Item
	for i := 0; i < s.Len(); i++ {
		out = append(out, s.Item(i))
	}
	return out
}

func focusedSel(t *testing.T, w *Workspace) (string, string) {
	t.Helper()
	id, ed := w.listResults().list.Focused()
	if ed == nil {
		return w.listResults().m.PathOf(id), ""
	}
	r := ed.Selections().Main()
	return w.listResults().m.PathOf(id), ed.TextView().Text.Slice(r.From(), r.To()).String()
}

// Promise 1/2: a step into a folded file, esc, and typing at once (no frame
// between): the typing lands on the match in c.go, b.go untouched.
func TestNBFindFoldedEscTypeNoFrame(t *testing.T) {
	w, s := foldedFind(t)
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEscape, 0)
	s.typ("X")
	s.frame()
	if b := mbText(w, "b.go"); b != "one\nbeta two\n" {
		t.Fatalf("b.go changed: %q", b)
	}
	if c := mbText(w, "c.go"); c != "three\nX four\n" {
		t.Fatalf("c.go %q, want the match replaced", c)
	}
}

// The step itself (box open) already shows the match: the fold is open
// and the caret and selection are on it after the next frame, in c.go.
func TestNBFindFoldedStepShowsMatch(t *testing.T) {
	w, s := foldedFind(t)
	s.press(port.KeyEnter, 0)
	s.frame()
	if p, sel := focusedSel(t, w); p != "c.go" || sel != "beta" {
		t.Fatalf("after the step: %q %q", p, sel)
	}
	for _, hd := range w.listResults().m.Heads() {
		if hd.Folded {
			t.Fatalf("a fold still hides the match: %+v", hd)
		}
	}
	// on screen
	vis := false
	id, _ := w.listResults().list.Focused()
	for _, v := range w.listResults().list.Visible() {
		vis = vis || v == id
	}
	if !vis {
		t.Fatal("the match's excerpt is not painted")
	}
}

// shift-enter back from the folded file's match to b.go: b.go selected.
func TestNBFindFoldedBackToUnfolded(t *testing.T) {
	w, s := foldedFind(t)
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEnter, port.ModShift)
	s.press(port.KeyEscape, 0)
	s.frame()
	if p, sel := focusedSel(t, w); p != "b.go" || sel != "beta" {
		t.Fatalf("back: %q %q", p, sel)
	}
	if strings.Contains(w.FindCount()+w.Message(), "wrapped") {
		t.Fatalf("false wrap: %q", w.Message())
	}
}

// The person folds c.go again while the match is current, then esc: the
// match is shown again (its fold opened) or nothing is selected unseen;
// typing never lands in b.go.
func TestNBFindFoldToggledMidFind(t *testing.T) {
	w, s := foldedFind(t)
	s.press(port.KeyEnter, 0)
	s.frame()
	var cHead view.ItemID
	for _, hd := range w.listResults().m.Heads() {
		if strings.Contains(hd.Key, "c.go") {
			cHead = hd.ID
		}
	}
	w.mbFold(s.h, w.listResults(), true, cHead)
	s.frame()
	s.press(port.KeyEscape, 0)
	s.typ("X")
	s.frame()
	if b := mbText(w, "b.go"); b != "one\nbeta two\n" {
		t.Fatalf("typing landed in b.go: %q", b)
	}
	if c := mbText(w, "c.go"); c != "three\nX four\n" && c != "three\nbeta four\n" {
		t.Fatalf("c.go %q", c)
	}
}

// cmd-K right after esc onto a match just unfolded (not yet painted) never
// comments elsewhere (R90(2): it refuses or acts on c.go); with a frame
// between, it comments on c.go.
func TestNBFindFoldedCommentKey(t *testing.T) {
	w, s := foldedFind(t)
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEscape, 0)
	w.Run(s.h, CmdComment)
	if w.comp != nil && compPath(w) != "c.go" {
		t.Fatalf("comment box opened on %q before the match was painted", compPath(w))
	}

	w, s = foldedFind(t)
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEscape, 0)
	s.frame()
	w.Run(s.h, CmdComment)
	s.frame()
	if w.comp == nil || compPath(w) != "c.go" {
		t.Fatalf("cmd-K after the frame: box %v, %q", w.comp != nil, w.Message())
	}
}

// One buffer in two sides (cmd-\): find in side two selects only there.
func TestNBFindSecondViewOwnCaret(t *testing.T) {
	text := "x\n" + strings.Repeat("filler\n", 10) + "needle here\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	w.Run(s.h, CmdTabSplit)
	s.frame()
	vs := views(w, "a.go")
	if vs[0] == nil || vs[1] == nil || vs[0] == vs[1] {
		t.Fatalf("no split: %v", vs)
	}
	searched := w.cur.ed
	other := vs[0]
	if other == searched {
		other = vs[1]
	}
	other.SelectRange(s.h, 0, 0)
	s.chord('f', 0)
	s.typ("needle")
	s.press(port.KeyEscape, 0)
	s.frame()
	r := searched.Selections().Main()
	if got := searched.Text()[r.From():r.To()]; got != "needle" {
		t.Fatalf("searched view selects %q", got)
	}
	if o := other.Selections().Main(); o.From() != 0 || o.To() != 0 {
		t.Fatalf("the other view's caret moved: %d-%d", o.From(), o.To())
	}
}

func agentInsert(t *testing.T, b *buffer.Buffer, at int, text string) {
	t.Helper()
	snap := b.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

func agentDelete(t *testing.T, b *buffer.Buffer, from, to int) {
	t.Helper()
	snap := b.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: from, End: to})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// An agent edit that moves the current match between the step and esc:
// the selection is the match where it is now, and typing replaces it.
func TestNBFindAgentMovesMatch(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "foo one\nfoo two\n"})
	s.chord('f', 0)
	s.typ("foo")
	s.press(port.KeyEnter, 0) // 2 of 2, offset 8
	agentInsert(t, w.cur.doc.Buf, 0, "// agent\n")
	s.press(port.KeyEscape, 0)
	s.typ("Z")
	s.frame()
	if got := w.cur.ed.Text(); got != "// agent\nfoo one\nZ two\n" {
		t.Fatalf("text %q", got)
	}
}

// The agent deletes the current match before esc: nothing is replaced but
// a match of the query (or nothing is selected).
func TestNBFindAgentDeletesMatch(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "foo one\nfoo two\nfoo three\n"})
	s.chord('f', 0)
	s.typ("foo")
	s.press(port.KeyEnter, 0) // 2 of 3 at 8
	agentDelete(t, w.cur.doc.Buf, 8, 11)
	s.press(port.KeyEscape, 0)
	r := w.cur.ed.Selections().Main()
	if got := w.cur.ed.Text()[r.From():r.To()]; got != "foo" && got != "" {
		t.Fatalf("selection %q after the match was deleted", got)
	}
}

// Promise 4: a press before the frame after esc (a find jump pending) does
// not scroll to the match.
func TestNBFindJumpCancelledByPressAfterEsc(t *testing.T) {
	text := "top line\n" + strings.Repeat("filler\n", 300) + "needle\n" + strings.Repeat("filler\n", 300)
	w, s := newFind(t, map[string]string{"a.go": text})
	s.chord('f', 0)
	s.typ("needle")
	s.press(port.KeyEscape, 0)
	click := port.Point{X: w.fileRect().Min.X + 80, Y: w.fileRect().Min.Y + 40}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: click, Clicks: 1})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: click})
	s.frame()
	if top := w.cur.ed.TopLine(); top != 0 {
		t.Fatalf("scrolled to %d after a press", top)
	}
}

// Promise 4 in a multibuffer: typing a query whose match is off screen,
// then a press, never scrolls the list.
func TestNBFindListRevealCancelledOnClick(t *testing.T) {
	long := strings.Repeat("filler\n", 200)
	files := map[string]string{"a.go": "alpha\n", "b.go": long + "needle\n", "c.go": long}
	w, s := newFind(t, files)
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-200", "b.go:1-201"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.setFocus(s.h, paneRight)
	w.listResults().list.FocusItem(paneHost{s.h}, w.listResults().m.Snapshot().Item(1).ID)
	s.frame()
	before := w.listResults().list.Visible()
	s.chord('f', 0)
	s.typ("needle")
	r := w.lay.body[w.roleSide(paneRight)]
	click := port.Point{X: r.Min.X + 80, Y: r.Min.Y + 60}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: click, Clicks: 1})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: click})
	s.frame()
	after := w.listResults().list.Visible()
	if len(before) == 0 || len(after) == 0 || before[0] != after[0] {
		t.Fatalf("the list scrolled: %v -> %v", before, after)
	}
}

// Promise 3: the wrap words with one match and with none, and cmd-shift-G
// from before the only match (a true wrap).
func TestNBFindWrapWordsOneAndNone(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "x foo y\n"})
	s.chord('f', 0)
	s.typ("foo")
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 0, 0) // before the only match
	s.chord('g', 0)
	if got := w.FindCount(); got != "1 of 1" {
		t.Fatalf("cmd-G from before the only match: %q", got)
	}
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.chord('g', port.ModShift)
	if got := w.FindCount(); got != "wrapped to bottom · 1 of 1" {
		t.Fatalf("cmd-shift-G from before the only match: %q", got)
	}
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 8, 8)
	s.chord('g', port.ModShift)
	if got := w.FindCount(); got != "1 of 1" {
		t.Fatalf("cmd-shift-G from after the only match: %q", got)
	}
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 8, 8)
	s.chord('g', 0)
	if got := w.FindCount(); got != "wrapped to top · 1 of 1" {
		t.Fatalf("cmd-G from after the only match: %q", got)
	}
	s.press(port.KeyEscape, 0)
	s.chord('f', 0)
	s.typ("zzz")
	s.press(port.KeyEnter, 0)
	if got := w.FindCount(); got != "no matches" {
		t.Fatalf("none: %q", got)
	}
	s.press(port.KeyEnter, port.ModShift)
	if got := w.FindCount(); got != "no matches" {
		t.Fatalf("none, back: %q", got)
	}
}

// cmd-shift-G with the caret inside a match (not selecting it): the match
// the caret is in is not "before"; the one before it is, no wrap.
func TestNBFindPreviousFromMiddle(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "foo foo foo\n"})
	s.chord('f', 0)
	s.typ("foo")
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 5, 5) // inside the second
	s.chord('g', port.ModShift)
	if got := w.FindCount(); got != "2 of 3" && got != "1 of 3" {
		t.Fatalf("from inside the second: %q", got)
	}
	if strings.Contains(w.FindCount(), "wrapped") {
		t.Fatalf("false wrap %q", w.FindCount())
	}
}

// A match on the last line (no line break after it), wrapped long lines and
// a narrow pane: after a step the match is on screen and selected.
func TestNBFindLastLineNarrowWrapped(t *testing.T) {
	long := strings.Repeat("word ", 400)
	text := strings.Repeat(long+"\n", 30) + "the end needle"
	w, s := newFind(t, map[string]string{"a.go": text})
	s.size = port.Point{X: 400, Y: 500}
	s.frame()
	w.cur.ed.Wrap = true
	s.frame()
	s.chord('f', 0)
	s.typ("needle")
	s.press(port.KeyEscape, 0)
	s.frame()
	r := w.cur.ed.Selections().Main()
	if got := w.cur.ed.Text()[r.From():r.To()]; got != "needle" {
		t.Fatalf("selected %q", got)
	}
	top, bot, vh, ok := w.cur.ed.RowInView(r.From())
	if !ok || top < 0 || bot > vh {
		t.Fatalf("match not on screen: %v %v %v %v", top, bot, vh, ok)
	}
}

// Non-ASCII: a right-to-left word and a decomposed accent are selected
// whole; an unsaved edit is searched as it is now.
func TestNBFindNonASCIIAndUnsaved(t *testing.T) {
	text := "שלום עולם\ncafé au lait\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	for _, q := range []string{"עולם", "é au"} {
		w.cur.ed.SelectRange(s.h, 0, 0)
		s.chord('f', 0)
		s.typ(q)
		s.press(port.KeyEscape, 0)
		r := w.cur.ed.Selections().Main()
		if got := w.cur.ed.Text()[r.From():r.To()]; got != q {
			t.Fatalf("%q selected %q", q, got)
		}
	}
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.typ("unsaved ")
	s.chord('f', 0)
	s.typ("unsaved")
	if got := w.FindCount(); got != "1 of 1" {
		t.Fatalf("unsaved text: %q", got)
	}
}

// Promise 5: from the Keys tab, go to line from quick open, and find or go
// to line from search's box, never act on the file behind.
func TestNBKeysTabBoxesNeverReachHiddenFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(s *surface)
		then func(s *surface)
	}{
		{"quick open, go to line", func(s *surface) { s.chord('p', 0) }, func(s *surface) { s.w.Run(s.h, CmdGoToLine) }},
		{"quick open, find next", func(s *surface) { s.chord('p', 0) }, func(s *surface) { s.chord('g', 0) }},
		{"search, find", func(s *surface) { s.w.Run(s.h, CmdSearch) }, func(s *surface) { s.chord('f', 0) }},
		{"search, go to line", func(s *surface) { s.w.Run(s.h, CmdSearch) }, func(s *surface) { s.w.Run(s.h, CmdGoToLine) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, s := newFind(t, map[string]string{"a.go": abc})
			w.lastFind = "b"
			w.Run(s.h, CmdKeysList)
			s.frame()
			tc.open(s)
			s.frame()
			tc.then(s)
			s.frame()
			if w.inp != nil && (w.inp.kind == inputFind || w.inp.kind == inputGoto) {
				t.Fatalf("a box opened over the hidden file: kind %d", w.inp.kind)
			}
			if w.Message() == "" {
				t.Fatal("refused without a word")
			}
		})
	}
}

func TestNBGotoPasteBreak(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.Run(s.h, CmdGoToLine)
	s.w.Event(s.h, port.PasteEvent{Text: "2\n"})
	if got := w.inp.ed.Text(); got != "2" {
		t.Fatalf("go to line box %q", got)
	}
}

func TestNBQuickOpenRefreshLandsClosed(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	gate := make(chan struct{})
	w.SetPaths(func(_ context.Context, fresh bool) ([]string, error) {
		if fresh {
			<-gate
			return []string{"a.go", "z.go"}, nil
		}
		return []string{"a.go"}, nil
	})
	s.chord('p', 0)
	for i := 0; i < 200 && w.files.paths == nil; i++ {
		s.frame()
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	ih := &invHost{testHost: s.h}
	close(gate)
	drain(w, ih)
	if w.files.asking || !ih.invalidated {
		t.Fatalf("asking %v invalidated %v", w.files.asking, ih.invalidated)
	}
	s.chord('p', 0)
	s.typ("z")
	s.frame()
	if rows, _ := w.QuickRows(); len(rows) == 0 || rows[0] != "z.go" {
		t.Fatalf("the fresh list: %v", rows)
	}
}

// An error on the first ask also ends "refreshing…" with a repaint.
func TestNBQuickOpenRefreshErrorInvalidates(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.SetPaths(func(context.Context, bool) ([]string, error) { return nil, context.DeadlineExceeded })
	s.chord('p', 0)
	ih := &invHost{testHost: s.h}
	drain(w, ih)
	if w.files.asking || !ih.invalidated {
		t.Fatalf("asking %v invalidated %v", w.files.asking, ih.invalidated)
	}
	if say, _ := w.openSay(); say == "refreshing…" {
		t.Fatalf("still says %q", say)
	}
}

func compPath(w *Workspace) string {
	if w.comp.mbItem != 0 {
		return w.listResults().m.PathOf(w.comp.mbItem)
	}
	return w.comp.tab.path
}

// ---------------------------------------------------------------- fix round 1

// offscreenFind is a file whose only "needle" is far below the view, find
// stepped onto it and closed with esc, no frame since.
func offscreenFind(t *testing.T) (*Workspace, *surface) {
	t.Helper()
	text := "top\n" + strings.Repeat("filler\n", 300) + "needle here\n" + strings.Repeat("filler\n", 50)
	w, s := newFind(t, map[string]string{"a.go": text})
	s.chord('f', 0)
	s.typ("needle")
	s.press(port.KeyEscape, 0)
	return w, s
}

// A plain file: cmd-K before the frame refuses at most once; typed words
// meanwhile never reach the code; after the frame cmd-K comments on the
// match's line.
func TestNBFindEscCommentRetryPlainFile(t *testing.T) {
	w, s := offscreenFind(t)
	before := w.cur.ed.Text()
	w.Run(s.h, CmdComment)
	if w.comp != nil {
		s.frame()
		if w.comp.first != 302 {
			t.Fatalf("box on line %d", w.comp.first)
		}
		return
	}
	s.typ("oops")
	s.w.Event(s.h, port.PasteEvent{Text: "pasted"})
	if w.cur.ed.Text() != before {
		t.Fatal("words typed after a refused cmd-K reached the code")
	}
	s.frame()
	w.Run(s.h, CmdComment)
	s.frame()
	if w.comp == nil || w.comp.first != 302 {
		t.Fatalf("cmd-K after the frame: box %v, %q", w.comp != nil, w.Message())
	}
}

// Typing, paste and delete right after esc (no frame) act on the match.
func TestNBFindEscEditsNoFrame(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(s *surface)
		want string
	}{
		{"type", func(s *surface) { s.typ("X") }, "X here"},
		{"paste", func(s *surface) { s.w.Event(s.h, port.PasteEvent{Text: "P"}) }, "P here"},
		{"delete", func(s *surface) { s.press(port.KeyBackspace, 0) }, " here"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, s := offscreenFind(t)
			tc.do(s)
			s.frame()
			if !strings.Contains(w.cur.ed.Text(), "\n"+tc.want+"\n") {
				t.Fatalf("line 302 not %q", tc.want)
			}
		})
	}
}

// A refused cmd-K, then another command (a find step), then cmd-K after a
// frame: the step ended the hold, the key acts.
func TestNBFindRefusedThenStepThenComment(t *testing.T) {
	w, s := offscreenFind(t)
	w.Run(s.h, CmdComment)
	s.chord('g', 0) // find next: the box opens and steps (one match: wraps to it)
	s.press(port.KeyEscape, 0)
	s.frame()
	w.Run(s.h, CmdComment)
	s.frame()
	if w.comp == nil || w.comp.first != 302 {
		t.Fatalf("box %v, %q", w.comp != nil, w.Message())
	}
}

// No loop (R60a): an agent edits another line before every frame; one
// cmd-K per frame after find opens the box by the second press.
func TestNBFindCommentNoLoopUnderStream(t *testing.T) {
	w, s := offscreenFind(t)
	for i := 0; i < 2 && w.comp == nil; i++ {
		agentInsert(t, w.cur.doc.Buf, 0, "// agent\n")
		w.Run(s.h, CmdComment)
		s.frame()
	}
	if w.comp == nil {
		t.Fatalf("two cmd-K under a stream: no box, %q", w.Message())
	}
}

// A press on a multibuffer header (the keys held off the code), then a
// find step into an excerpt: the step is a caret move, the hold ends;
// cmd-K after a frame comments there, and typing lands on the match.
func TestNBFindStepEndsHeaderHold(t *testing.T) {
	w, s := foldedFind(t)
	s.press(port.KeyEscape, 0)
	s.frame()
	l := w.listResults().list
	l.OffText, l.Refused = true, false // as a press on a header row leaves it
	s.chord('g', 0)
	s.press(port.KeyEscape, 0)
	s.frame()
	if l.OffText {
		t.Fatal("a find step left the keys held off the code")
	}
	w.Run(s.h, CmdComment)
	s.frame()
	if w.comp == nil {
		t.Fatalf("cmd-K after the step: %q", w.Message())
	}
}

// The review tab: find opens over the review's list (owner, 2026-12-08:
// it refused there before; reviewfind.go).
func TestNBFindReviewTabRefuses(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-alt-R")
	s.frame()
	s.chord('f', 0)
	if w.inp == nil || w.inp.kind != inputFind || !w.inp.review() {
		t.Fatalf("find not opened over the review: focus %q, said %q", w.Focus(), w.Message())
	}
}

// The agent moves, duplicates or deletes the current match before the
// next step: enter and shift-enter go from where the current was.
func TestNBFindStepAfterAgentEdits(t *testing.T) {
	text := "foo one\nfoo two\nfoo three\n"
	selected := func(w *Workspace) (string, int) {
		r := w.cur.ed.Selections().Main()
		return w.cur.ed.Text()[r.From():r.To()], w.cur.ed.TextView().Text.OffsetToPoint(r.From()).Line
	}
	for _, tc := range []struct {
		name  string
		edit  func(t *testing.T, w *Workspace)
		back  bool
		line  int // 0-based line of the match landed on
		words string
	}{
		{"moved, next", func(t *testing.T, w *Workspace) { agentInsert(t, w.cur.doc.Buf, 0, "x\n") }, false, 3, ""},
		{"duplicated before, next", func(t *testing.T, w *Workspace) { agentInsert(t, w.cur.doc.Buf, 8, "foo ") }, false, 2, ""},
		{"deleted, next", func(t *testing.T, w *Workspace) { agentDelete(t, w.cur.doc.Buf, 8, 11) }, false, 2, ""},
		{"deleted, previous", func(t *testing.T, w *Workspace) { agentDelete(t, w.cur.doc.Buf, 8, 11) }, true, 0, ""},
		{"line deleted, previous", func(t *testing.T, w *Workspace) { agentDelete(t, w.cur.doc.Buf, 8, 16) }, true, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, s := newFind(t, map[string]string{"a.go": text})
			s.chord('f', 0)
			s.typ("foo")
			s.press(port.KeyEnter, 0) // 2 of 3
			tc.edit(t, w)
			var m port.Mods
			if tc.back {
				m = port.ModShift
			}
			s.press(port.KeyEnter, m)
			if strings.Contains(w.FindCount(), "wrapped") {
				t.Fatalf("false wrap: %q", w.FindCount())
			}
			s.press(port.KeyEscape, 0)
			s.frame()
			if got, line := selected(w); got != "foo" || line != tc.line {
				t.Fatalf("landed on %q line %d, want foo on line %d", got, line, tc.line)
			}
		})
	}
}

// drain runs posted jobs until the file list stops asking (5 s at most):
// the loader is a goroutine, which a loaded machine may run late.
func drain(w *Workspace, h *invHost) {
	for end := time.Now().Add(5 * time.Second); w.files.asking && time.Now().Before(end); {
		w.runJobs(h)
		time.Sleep(time.Millisecond)
	}
}
