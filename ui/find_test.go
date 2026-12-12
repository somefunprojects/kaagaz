package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
)

// Find in file (finding-things job 1): one test or more per promise.

func newFind(t *testing.T, files map[string]string) (*Workspace, *surface) {
	t.Helper()
	w, _, s := newMemWorkspace(t, files, "a.go", nil)
	s.c.keep = true
	s.settle()
	return w, s
}

func (s *surface) chord(r rune, m port.Mods) {
	s.w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: r, Mods: m | port.ModCmd})
}

func (s *surface) press(k port.Key, m port.Mods) {
	s.w.Event(s.h, port.KeyEvent{Key: k, Mods: m})
	checkSides(s, "a key")
}

func (s *surface) typ(text string) { (&Driver{W: s.w, H: s.h}).Type(text) }

func (s *surface) sel() (int, int) {
	r := s.w.cur.ed.Selections().Main()
	return r.From(), r.To()
}

// findTints is the find spans the file pane's editor gets for its whole
// text: [from, to, 1 for current].
func findTints(w *Workspace) [][3]int {
	snap := w.cur.doc.Buf.Snapshot()
	var out [][3]int
	for _, d := range w.cur.ed.Decor(snap, 0, snap.Text().Len()) {
		switch d.Bg {
		case w.th.Tints.Find:
			out = append(out, [3]int{d.From, d.To, 0})
		case w.th.Tints.FindCurrent:
			out = append(out, [3]int{d.From, d.To, 1})
		}
	}
	return out
}

const abc = "alpha beta\ngamma beta\nbeta delta\n" // beta at 6, 17, 22

// 1: cmd-F opens the box at the top of the file pane with the keys, seeded
// from a one-line selection, else the last query, its text selected;
// again, it selects the text.
func TestFindOpensSeeded(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.w.cur.ed.SelectRange(s.h, 17, 21)
	s.chord('f', 0)
	s.frame()
	if w.Focus() != "find" || w.CaretIn() != "find" || w.inp.ed.Text() != "beta" || w.FindCount() != "2 of 3" {
		t.Fatalf("focus %q caret in %q box %q count %q", w.Focus(), w.CaretIn(), w.inp.ed.Text(), w.FindCount())
	}
	if r := w.inp.ed.Selections().Main(); r.From() != 0 || r.To() != 4 {
		t.Fatalf("box selection %v", r)
	}
	if b, f := w.lay.inputBox, w.fileRect(); b.Dy() <= 0 || b.Max.Y != f.Min.Y || b.Min.Y < w.fileTitleRect().Max.Y {
		t.Fatalf("box %v, file %v, header %v: not at the top of the pane under the header", b, f, w.fileTitleRect())
	}
	w.inp.ed.SelectRange(s.h, 4, 4)
	s.chord('f', 0)
	if r := w.inp.ed.Selections().Main(); r.From() != 0 || r.To() != 4 {
		t.Fatalf("cmd-F again: box selection %v", r)
	}
	s.press(port.KeyEscape, 0)
	s.w.cur.ed.SelectRange(s.h, 0, 15) // two lines: the last query
	s.chord('f', 0)
	if w.inp.ed.Text() != "beta" {
		t.Fatalf("seeded %q, want the last query", w.inp.ed.Text())
	}
}

// 2: every match tinted as typed, the current stronger and in view; the
// count; the case rule.
func TestFindTintsAsTyped(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('f', 0)
	if got := w.FindCount(); got != "" || len(findTints(w)) != 0 {
		t.Fatalf("empty query: count %q tints %v", got, findTints(w))
	}
	s.typ("b") // no frame in between: the count is true at once
	if got := w.FindCount(); got != "1 of 3" {
		t.Fatalf("count %q", got)
	}
	s.typ("eta")
	if got, want := fmt.Sprint(findTints(w)), "[[6 10 1] [17 21 0] [22 26 0]]"; got != want {
		t.Fatalf("tints %s, want %s", got, want)
	}
	s.typ("x")
	if got := w.FindCount(); got != "no matches" || len(findTints(w)) != 0 {
		t.Fatalf("count %q tints %v", got, findTints(w))
	}
	if from, to := s.sel(); from != 0 || to != 0 {
		t.Fatalf("typing moved the caret to %d-%d", from, to)
	}
	if w.Text() != abc {
		t.Fatal("typing in the box changed the code")
	}
}

func TestFindCaseRule(t *testing.T) {
	text := "Foo foo FOO\nÉcole école\nstraße STRASSE Straẞe\n東京 🙂 東京🙂\n  \nK ſ\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	for _, c := range []struct{ q, count string }{
		{"foo", "1 of 3"}, {"Foo", "1 of 1"}, {"FOO", "1 of 1"}, {"école", "1 of 2"}, {"École", "1 of 1"},
		{"straße", "1 of 2"}, // ẞ is ß's capital (simple folding); "SS" is not ß
		{"東京", "1 of 2"}, {"🙂", "1 of 2"}, {"京🙂", "1 of 1"}, {"  ", "1 of 1"}, {" ", "1 of 10"},
		{strings.Repeat("foo ", 10), "no matches"},
		{"k", "1 of 1"}, {"s", "1 of 6"}, // the Kelvin sign is k; ſ is s (the fast scan looks for every lead byte)
	} {
		w.cur.ed.SelectRange(s.h, 0, 0)
		s.chord('f', 0)
		s.typ(c.q)
		if got := w.FindCount(); got != c.count {
			t.Errorf("%q: %q, want %q", c.q, got, c.count)
		}
		s.press(port.KeyEscape, 0)
	}
}

// Overlapping matches: left to right, none overlapping ("aa" in "aaaa" is two).
func TestFindOverlap(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "aaaa\n"})
	s.chord('f', 0)
	s.typ("aa")
	if got := fmt.Sprint(findTints(w)); got != "[[0 2 1] [2 4 0]]" {
		t.Fatal(got)
	}
}

// 2: the current match is scrolled into view, the caret staying.
func TestFindRevealsCurrent(t *testing.T) {
	text := strings.Repeat("filler\n", 300) + "needle\n" + strings.Repeat("filler\n", 300)
	w, s := newFind(t, map[string]string{"a.go": text})
	s.chord('f', 0)
	s.typ("needle")
	s.frame()
	if top, rows := w.cur.ed.TopLine(), int(w.fileRect().Dy()/w.cur.ed.LineHeight()); top > 300 || top+rows-1 < 300 {
		t.Fatalf("top line %d: line 300 not in view", top)
	}
	if from, _ := s.sel(); from != 0 {
		t.Fatalf("caret moved to %d", from)
	}
}

// 3: enter / shift-enter, cmd-G / cmd-shift-G in the box; wrapping both
// ways, said until the next move or edit; the first current is the first
// at or after the caret.
func TestFindNextPreviousWrap(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.cur.ed.SelectRange(s.h, 23, 23) // after the last match's start
	s.chord('f', 0)
	s.typ("beta")
	if got := w.FindCount(); got != "1 of 3" { // none at or after: the first
		t.Fatalf("count %q", got)
	}
	w.cur.ed.SelectRange(s.h, 7, 7)
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 7, 7)
	s.chord('f', 0) // seeded with the last query
	if got := w.FindCount(); got != "2 of 3" {
		t.Fatalf("from the caret at 7: %q", got)
	}
	s.press(port.KeyEnter, 0)
	if got, f := w.FindCount(), s.selS(); got != "3 of 3" || f != "22-26" {
		t.Fatalf("enter: %q, selection %s", got, f)
	}
	s.press(port.KeyEnter, 0)
	if got, f := w.FindCount(), s.selS(); got != "wrapped to top · 1 of 3" || f != "6-10" {
		t.Fatalf("enter past the last: %q, selection %s", got, f)
	}
	s.press(port.KeyEnter, port.ModShift)
	if got := w.FindCount(); got != "wrapped to bottom · 3 of 3" {
		t.Fatalf("shift-enter past the first: %q", got)
	}
	s.chord('g', port.ModShift)
	if got := w.FindCount(); got != "2 of 3" {
		t.Fatalf("cmd-shift-G: %q", got)
	}
	s.chord('g', 0)
	s.chord('g', 0)
	if got := w.FindCount(); got != "wrapped to top · 1 of 3" {
		t.Fatalf("cmd-G twice: %q", got)
	}
	w.inp.ed.SelectRange(s.h, 0, 4)
	s.typ("bet") // an edit of the query ends the note; the current is from the caret (6-10)
	s.typ("a")
	if got := w.FindCount(); got != "1 of 3" {
		t.Fatalf("after an edit of the query: %q", got)
	}
	// a single match: enter wraps to it
	s.chord('f', 0) // the text selected
	s.typ("delta")
	s.press(port.KeyEnter, 0)
	if got := w.FindCount(); got != "wrapped to top · 1 of 1" {
		t.Fatalf("single: %q", got)
	}
	// enter held down: as many steps, never a newline in the box or the code
	for range 50 {
		s.press(port.KeyEnter, 0)
	}
	if w.inp.ed.Text() != "delta" || w.Text() != abc {
		t.Fatalf("box %q, code changed: %v", w.inp.ed.Text(), w.Text() != abc)
	}
}

func (s *surface) selS() string {
	a, b := s.sel()
	return fmt.Sprintf("%d-%d", a, b)
}

// 3: in the presets cmd-shift-G is find previous, as in both IDEs (the
// R86 table: the review pane moved to cmd-alt-R); VS Code has shift-F3
// too; and shift-enter in the box.
func TestFindPresetKeys(t *testing.T) {
	for _, p := range []Preset{PresetVSCode, PresetJetBrains} {
		k := PresetKeymap(p)
		g, _ := ParseKey("cmd-shift-G")
		want := []string{"cmd-shift-G"}
		if p == PresetVSCode {
			want = append(want, "shift-F3")
		}
		if k.Command(g) != CmdFindPrevious || !slices.Equal(spelt(k.Keys(CmdFindPrevious)), want) {
			t.Errorf("%v: cmd-shift-G is %q, previous has %v", p, k.Command(g), k.Keys(CmdFindPrevious))
		}
		f, _ := ParseKey("cmd-F")
		if k.Command(f) != CmdFind {
			t.Errorf("%v: cmd-F is %q", p, k.Command(f))
		}
	}
	// a host that keeps cmd-F: the keymap drops it; Lost (the text view's
	// keys) is not where a command's key is reported: Unbound is
	f, _ := ParseKey("cmd-F")
	k, err := HostKeymap(PresetVSCode, nil, []port.Stroke{f})
	if err != nil || k.Command(f) != "" || k.Lost() != nil || !strings.Contains(strings.Join(k.Unbound(), " "), CmdFind) {
		t.Fatalf("err %v, cmd-F runs %q, lost %v, unbound %v", err, k.Command(f), k.Lost(), k.Unbound())
	}
}

// 4: esc closes, the keys go back, the caret selects the current match; no
// match: the caret stays. Esc twice: the second is the pane's.
func TestFindEsc(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.cur.ed.SelectRange(s.h, 12, 12)
	s.chord('f', 0)
	s.typ("beta")
	s.press(port.KeyEscape, 0)
	if w.inp != nil || w.Focus() != "file" || w.CaretIn() != "file" || s.selS() != "17-21" {
		t.Fatalf("open %v focus %q caret in %q selection %s", w.inp != nil, w.Focus(), w.CaretIn(), s.selS())
	}
	s.press(port.KeyEscape, 0) // the editor's: the selection collapses
	w.cur.ed.SelectRange(s.h, 3, 3)
	s.chord('f', 0)
	s.typ("zzz")
	s.press(port.KeyEscape, 0)
	if s.selS() != "3-3" {
		t.Fatalf("no match: caret %s", s.selS())
	}
	s.frame()
	if w.lay.inputBox.Dy() != 0 || len(findTints(w)) != 0 {
		t.Fatal("closed: the row or the tints stayed")
	}
}

// 4: cmd-G with the box closed opens it on the last query (not on the
// selection) and steps from the caret: from a selected match to the next;
// from a plain caret to the first at or after it, "wrapped to top" if that
// is above it. cmd-shift-G steps back. In the presets shift-F3 is previous.
func TestFindAgainClosed(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('g', 0)
	if w.inp != nil || !strings.Contains(w.Message(), "Nothing to find") {
		t.Fatalf("no query yet: open %v %q", w.inp != nil, w.Message())
	}
	s.chord('f', 0)
	s.typ("beta")
	s.press(port.KeyEscape, 0) // selects 6-10
	s.chord('g', 0)
	if w.inp == nil || w.inp.ed.Text() != "beta" || s.selS() != "17-21" || w.FindCount() != "2 of 3" {
		t.Fatalf("open %v selection %s say %q", w.inp != nil, s.selS(), w.FindCount())
	}
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 0, 5) // "alpha": not the query, and not where it opens
	s.chord('g', port.ModShift)
	if w.inp.ed.Text() != "beta" || s.selS() != "22-26" || w.FindCount() != "wrapped to bottom · 3 of 3" {
		t.Fatalf("back: box %q selection %s say %q", w.inp.ed.Text(), s.selS(), w.FindCount())
	}
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 17, 17) // a caret at a match's start: that match
	s.chord('g', 0)
	if s.selS() != "17-21" || w.FindCount() != "2 of 3" {
		t.Fatalf("caret at a match: selection %s say %q", s.selS(), w.FindCount())
	}
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 27, 27) // after the last: the first, wrapped
	s.chord('g', 0)
	if s.selS() != "6-10" || w.FindCount() != "wrapped to top · 1 of 3" {
		t.Fatalf("after the last: selection %s say %q", s.selS(), w.FindCount())
	}
	s.press(port.KeyEscape, 0)
	w.cur.ed.ReplaceText(0, len(abc), "nothing\n")
	s.chord('g', 0)
	s.frame()
	if w.FindCount() != "no matches" || !strings.Contains(strings.Join(s.c.texts, "|"), "no matches") {
		t.Fatalf("say %q", w.FindCount())
	}
}

// 3: in the presets shift-F3 (previous) reaches find from the box: the
// box's own F-keys never swallow a command's key.
func TestFindPresetPreviousInTheBox(t *testing.T) {
	km := PresetKeymap(PresetVSCode)
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": abc}, "a.go", func(c *Config) { c.Keys = &km })
	s.settle()
	s.chord('f', 0)
	s.typ("beta")
	s.press(port.KeyF3, port.ModShift)
	if got := w.FindCount(); got != "wrapped to bottom · 3 of 3" {
		t.Fatalf("shift-F3 in the box: %q", got)
	}
	s.press(port.KeyF3, 0) // the view's demo key: nothing, and not into the box
	if w.inp == nil || w.inp.ed.Text() != "beta" {
		t.Fatal("F3 changed the box")
	}
}

// 5: the count and the tints follow the text: an agent's edit above the
// current match, of it, of all; the person's undo and redo.
func TestFindFollowsEdits(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.cur.ed.SelectRange(s.h, 12, 12)
	s.chord('f', 0)
	s.typ("beta")
	if got := w.FindCount(); got != "2 of 3" {
		t.Fatal(got)
	}
	if _, err := w.cur.ed.AgentReplace(0, 0, "beta\n"); err != nil { // a match above the current
		t.Fatal(err)
	}
	if got, ts := w.FindCount(), fmt.Sprint(findTints(w)); got != "3 of 4" || ts != "[[0 4 0] [11 15 0] [22 26 1] [27 31 0]]" {
		t.Fatalf("insert above: %q %s", got, ts)
	}
	if _, err := w.cur.ed.AgentReplace(22, 26, "BETX"); err != nil { // the current goes
		t.Fatal(err)
	}
	if got, ts := w.FindCount(), fmt.Sprint(findTints(w)); got != "3 of 3" || ts != "[[0 4 0] [11 15 0] [27 31 1]]" {
		t.Fatalf("current deleted: %q %s", got, ts)
	}
	text := w.Text()
	if _, err := w.cur.ed.AgentReplace(0, len(text), "none here\n"); err != nil {
		t.Fatal(err)
	}
	if got := w.FindCount(); got != "no matches" {
		t.Fatalf("all deleted: %q", got)
	}
	if _, err := w.cur.ed.AgentReplace(0, 0, "beta "); err != nil {
		t.Fatal(err)
	}
	if got := w.FindCount(); got != "1 of 1" {
		t.Fatalf("a match again: %q", got)
	}
	if from, to := s.sel(); from != to { // the agent's whole-text edit carries the caret; find selects nothing
		t.Fatalf("find selected %d-%d on an agent's edit", from, to)
	}
}

// 5, 8: the person's undo with the box open goes to the box's text, never
// the file; right after esc it undoes the person's last edit of the file;
// find adds no entry to the file's history.
func TestFindUndo(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.typ("X")
	s.chord('f', 0)
	s.typ("beta")
	s.chord('z', 0)
	if w.Text() != "X"+abc {
		t.Fatalf("cmd-Z in the box changed the file: %q", w.Text())
	}
	s.press(port.KeyEscape, 0)
	s.chord('z', 0)
	s.frame()
	s.chord('z', 0) // a second press, if the first only showed the change (after a frame showed it)
	if w.Text() != abc {
		t.Fatalf("cmd-Z after esc: %q", w.Text())
	}
	s.chord('z', port.ModShift)
	s.frame()
	s.chord('z', port.ModShift)
	if w.Text() != "X"+abc {
		t.Fatalf("redo: %q", w.Text())
	}
}

// 8: no key typed into the box lands in the code, nor a code key in the
// box: backspace, delete, arrows, a paste.
func TestFindKeysStayInTheBox(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.cur.ed.SelectRange(s.h, 12, 12)
	s.chord('f', 0) // no frame between any of these keys
	s.typ("bet")
	box := func(step, want string) {
		t.Helper()
		if got := w.inp.ed.Text(); got != want || w.Text() != abc || s.selS() != "12-12" {
			t.Fatalf("%s: box %q (want %q), code changed %v, caret %s", step, got, want, w.Text() != abc, s.selS())
		}
	}
	s.press(port.KeyBackspace, 0)
	box("backspace", "be")
	s.press(port.KeyLeft, 0)
	s.typ("X")
	box("left, X", "bXe")
	s.press(port.KeyDelete, 0)
	box("delete", "bX")
	s.press(port.KeyRight, port.ModCmd)
	s.press(port.KeyTab, 0)
	s.press(port.KeyUp, 0)
	s.press(port.KeyDown, 0)
	s.typ("Y")
	box("cmd-right, tab, up, down, Y", "bXY")
	s.chord('a', 0)
	s.typ("delta")
	box("cmd-A, typed over", "delta")
	s.chord('z', 0) // R110: first press undoes immediately in the box too
	box("cmd-Z once: the box's", "bXY")
	s.press(port.KeyRight, port.ModCmd)
	s.w.Event(s.h, port.PasteEvent{Text: "pasted"})
	box("paste", "bXYpasted")
	s.frame()
	box("a frame", "bXYpasted")
}

// The comment box takes its first keys before its first frame too (the
// same cause as find's box: an editor took no key before it was painted).
func TestFindCommentBoxKeysBeforeFrame(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('k', 0)
	s.typ("abc")
	s.press(port.KeyBackspace, 0)
	s.press(port.KeyLeft, 0)
	s.typ("X")
	if got := w.comp.ed.Text(); got != "aXb" || w.Text() != abc {
		t.Fatalf("comment box %q", got)
	}
}

// 6: in a multibuffer: the excerpts' text in order; next crosses excerpts;
// the count is across them all; the last wraps to the first; the same file
// in two excerpts counts in each.
func TestFindMultibuffer(t *testing.T) {
	files := map[string]string{"a.go": abc, "b.go": "one\nbeta two\nthree\nbeta four\n", "c.go": "x\nx\nbeta\n"}
	w, s := newFind(t, files)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:2-2", "c.go:3-3", "b.go:4-4"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.chord('\\', port.ModAlt)
	s.chord('\\', port.ModAlt) // the results' side: away and back (cmd-2 retired)
	s.frame()
	s.chord('f', 0)
	s.typ("beta")
	s.frame()
	if got := w.FindCount(); got != "1 of 3" {
		t.Fatalf("count %q, dump:\n%s", got, w.MultibufferDump())
	}
	var seen []string
	for range 3 {
		s.press(port.KeyEnter, 0)
		s.frame()
		id, ed := w.listResults().list.Focused()
		r := ed.Selections().Main()
		seen = append(seen, fmt.Sprintf("%s:%d", w.listResults().m.PathOf(id), r.From()))
	}
	if got := strings.Join(seen, " ") + " " + w.FindCount(); got != "c.go:4 b.go:19 b.go:4 wrapped to top · 1 of 3" {
		t.Fatalf("steps %s", got)
	}
	// tints in the excerpts: the current one strong, in its own item only
	id, ed := w.listResults().list.Focused()
	snap := ed.Doc.Buf.Snapshot()
	strong := 0
	for _, d := range ed.Decor(snap, 0, snap.Text().Len()) {
		if d.Bg == w.th.Tints.FindCurrent {
			strong++
		}
	}
	if strong != 1 {
		t.Fatalf("item %d: %d strong tints", id, strong)
	}
	// an excerpt removed while open: the count follows
	if err := w.OpenMultibuffer(s.h, []string{"b.go:2-2", "b.go:4-4"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.inp != nil {
		if got := w.FindCount(); got != "wrapped to top · 1 of 2" { // the same match, the note kept until a move
			t.Fatalf("after removing an excerpt: %q", got)
		}
	}
	s.press(port.KeyEscape, 0)
	if w.Focus() != "results" {
		t.Fatalf("esc: focus %q", w.Focus())
	}
}

// 7: a review pane with no review refuses, in words painted at 800 and 320 px.
func TestFindReviewPaneSays(t *testing.T) {
	for _, width := range []float32{800, 320} {
		w, s := newFind(t, map[string]string{"a.go": abc})
		s.size.X = width
		s.chord('R', port.ModAlt)
		s.frame()
		if w.Focus() != "review" {
			t.Fatalf("focus %q", w.Focus())
		}
		s.chord('f', 0)
		s.frame()
		painted := strings.Join(s.c.texts, " ")
		if w.inp != nil || !strings.Contains(painted, findNotHere) {
			t.Fatalf("%v px: open %v, painted %q", width, w.inp != nil, painted)
		}
	}
}

// R82: switching or closing the tab closes the box; each tab keeps its
// caret. A dt open of another file too.
func TestFindTabsCloseTheBox(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc, "b.go": "beta\n"})
	s.open("b.go")
	b := w.cur
	b.ed.SelectRange(s.h, 2, 2)
	s.open("a.go")
	s.chord('f', 0)
	s.typ("beta")
	s.open("b.go")
	if w.inp != nil || w.Focus() != "file" || s.selS() != "2-2" {
		t.Fatalf("open %v focus %q caret %s", w.inp != nil, w.Focus(), s.selS())
	}
	s.chord('f', 0)
	s.chord('w', 0) // close the tab: esc first (the caret on the match), then the close
	s.settle()
	if w.inp != nil || w.cur.path != "a.go" {
		t.Fatalf("open %v shown %s", w.inp != nil, w.cur.path)
	}
}

// The comment box: cmd-F while it is open keeps its words as a draft and
// opens find; cmd-K with find open comments on the selected match (R84:
// a find's selection is the person's).
func TestFindAndComposer(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.frame()
	s.chord('k', 0)
	if !w.Composing() {
		t.Fatal("no comment box")
	}
	s.typ("my words")
	s.chord('f', 0)
	if w.Composing() || w.inp == nil || w.Summary().Drafts != 1 {
		t.Fatalf("composing %v find %v drafts %d", w.Composing(), w.inp != nil, w.Summary().Drafts)
	}
	s.typ("delta")
	s.frame()
	s.chord('k', 0)
	if w.inp != nil || !w.Composing() || w.comp.first != 3 || w.comp.sel.Quote != "delta" {
		t.Fatalf("find %v composing %v on %+v", w.inp != nil, w.Composing(), w.comp)
	}
	// opening the comment box by any route closes find
	s.press(port.KeyEscape, 0)
	s.chord('f', 0)
	w.commentHere(s.h, w.cur, w.cur.ed.TextView(), 0, 5, 0)
	if w.inp != nil || !w.Composing() {
		t.Fatal("both open")
	}
}

// R84: esc then cmd-K comments on the selected match's line.
func TestFindEscThenComment(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('f', 0)
	s.typ("delta")
	s.frame()
	s.press(port.KeyEscape, 0)
	s.chord('k', 0)
	if !w.Composing() || w.comp.sel.Quote != "delta" {
		t.Fatalf("composing %v: %q", w.Composing(), w.Message())
	}
}

// The box at 320 px and at size 32: the header's name and counts are not
// covered; the field keeps its room; the count gives way.
func TestFindNarrowAndBig(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('f', 0)
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEnter, 0) // wrapped
	for _, size := range []float32{13, 32} {
		w.codeSize = size
		for _, width := range []float32{1100, 320} {
			s.size.X = width
			s.frame()
			b, tx := w.lay.inputBox, w.lay.inputText
			if b.Min.Y < w.fileTitleRect().Max.Y || tx.Dx() < min(2*w.th.Space.Side, b.Dx()-2*w.th.Space.Pad)-2*w.th.Space.Unit-1 {
				t.Fatalf("size %v width %v: box %v text %v header %v", size, width, b, tx, w.fileTitleRect())
			}
			if painted := strings.Join(s.c.texts, "|"); size == 13 && !strings.Contains(painted, "1 of 3") {
				t.Fatalf("width %v: the count is not painted whole: %q", width, painted) // the field gives way first
			}
			if b.Dy() < w.th.RowHeight(w.th.Code) {
				t.Fatalf("size %v: the box %v is lower than a row", size, b)
			}
			painted := strings.Join(s.c.texts, "|")
			if !strings.Contains(painted, "a.go") {
				t.Fatalf("size %v width %v: the file name went: %q", size, width, painted)
			}
		}
	}
}

// Keys before the next frame, cmd-F twice, esc twice.
func TestFindBeforeFrames(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('f', 0)
	s.chord('f', 0)
	s.typ("b")
	s.typ("e")
	s.press(port.KeyEnter, 0)
	if got := w.FindCount(); got != "2 of 3" {
		t.Fatalf("count %q", got)
	}
	s.press(port.KeyEscape, 0)
	s.press(port.KeyEscape, 0)
	if w.inp != nil || w.Focus() != "file" || w.Text() != abc {
		t.Fatalf("open %v focus %q", w.inp != nil, w.Focus())
	}
}

// A press outside the box closes it and does what it does there; a press
// in the box is the box's.
func TestFindPress(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('f', 0)
	s.typ("beta")
	s.frame()
	b := w.lay.inputText
	s.click(port.Point{X: b.Min.X + 2, Y: (b.Min.Y + b.Max.Y) / 2}, 1)
	if w.inp == nil || w.Focus() != "find" {
		t.Fatal("a press in the box closed it")
	}
	f := w.fileRect()
	s.click(port.Point{X: f.Min.X + 200, Y: f.Min.Y + 5}, 1)
	if w.inp != nil || w.Focus() != "file" {
		t.Fatalf("a press in the code: open %v focus %q", w.inp != nil, w.Focus())
	}
}

// 9: over 10,000 the count says "10,000+"; typing a query in a 10 MB file
// with 200,000 matches stays under a frame's budget per key.
func TestFindManyMatches(t *testing.T) {
	loadbudget.Watch(t)
	line := "a quick fox, a lazy dog and a needle sit by it.\n" // 49 bytes: 10 MB is 214,000 lines
	var b strings.Builder
	for range 10 << 20 / len(line) {
		b.WriteString(line)
	}
	text := b.String()
	if testing.Short() {
		text = text[:len(text)/10]
	}
	w, s := newFind(t, map[string]string{"a.go": text})
	s.chord('f', 0)
	var worst time.Duration
	for _, r := range "needle" {
		t0 := time.Now()
		s.typ(string(r))
		worst = max(worst, time.Since(t0))
	}
	got := w.FindCount()
	if !strings.HasSuffix(got, " of 10,000+") {
		t.Fatalf("count %q", got)
	}
	t0 := time.Now()
	s.typ(" ") // "needle " is still everywhere
	worst = max(worst, time.Since(t0))
	t.Logf("%d bytes, %d matches of %q: worst key %v", len(text), len(w.inp.find.ms), w.inp.ed.Text(), worst)
	for _, q := range []string{"e", "a"} { // a letter: the most matches
		w.inp.ed.SelectRange(s.h, 0, len(w.inp.ed.Text()))
		t0 := time.Now()
		s.typ(q)
		d := time.Since(t0)
		t.Logf("%q: %d matches, %v", q, len(w.inp.find.ms), d)
		worst = max(worst, d)
	}
	if !testing.Short() && worst > loadbudget.Budget(100*time.Millisecond) {
		t.Fatalf("a key took %v", worst)
	}
	s.frame()
}
