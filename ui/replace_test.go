package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Replace in the file (keys-replace): one test or more per promise.

// openRepl opens replace with query q typed in find and replacement r in
// the replace line, then paints a frame.
func (s *surface) openRepl(q, r string) {
	s.t.Helper()
	s.chord('f', 0)
	s.typ(q)
	s.w.Run(s.h, CmdReplace)
	if s.w.inp == nil || !s.w.inp.repl {
		s.t.Fatalf("replace did not open: %q", s.w.Message())
	}
	s.w.inp.ed.SelectRange(s.h, 0, len(s.w.inp.ed.Text()))
	s.typ(r)
	s.frame()
}

func (s *surface) replAll() { s.press(port.KeyEnter, port.ModCmd|port.ModAlt) }

func humanGroups(d *view.Document) int {
	u, _ := d.Hist.Groups(view.Human)
	return len(u)
}

// P1: the key, where the keys go, the second line.
func TestReplaceKeyOpens(t *testing.T) {
	vs, jb := PresetKeymap(PresetVSCode), PresetKeymap(PresetJetBrains)
	k, _ := ParseKey("cmd-alt-F")
	if vs.Command(k) != CmdReplace {
		t.Fatalf("VS Code cmd-alt-F is %q", vs.Command(k))
	}
	if r, _ := ParseKey("cmd-R"); jb.Command(r) != CmdReplace {
		t.Fatalf("JetBrains cmd-R is %q", jb.Command(r))
	}

	w, s := newFind(t, map[string]string{"a.go": abc})
	one := w.inputHeight()
	w.Run(s.h, CmdReplace) // no find text: the keys in find
	s.frame()
	if w.inp == nil || !w.inp.repl || w.inp.onRepl || w.Focus() != "find" {
		t.Fatalf("open %v", w.inp != nil)
	}
	if two := w.lay.inputBox.Dy(); two < 2*w.th.RowHeight(w.th.Code) || two <= one {
		t.Fatalf("box %v high, one line is %v", two, one)
	}
	if w.lay.inputText.Dy() <= 0 || w.lay.inputOther.Dy() <= 0 || w.lay.inputOther.Min.Y <= w.lay.inputText.Min.Y {
		t.Fatalf("lines %v %v", w.lay.inputText, w.lay.inputOther)
	}
	s.typ("beta")
	w.Run(s.h, CmdReplace) // find text there: the keys go to replace
	if !w.inp.onRepl || w.inp.query() != "beta" || w.inp.ed.Text() != "" {
		t.Fatalf("on replace %v query %q", w.inp.onRepl, w.inp.query())
	}
	s.press(port.KeyTab, 0)
	if w.inp.onRepl {
		t.Fatal("tab: still in replace")
	}
	s.press(port.KeyTab, port.ModShift)
	s.typ("B")
	if w.inp.replText() != "B" || w.inp.query() != "beta" || w.Text() != abc {
		t.Fatalf("typed into %q / %q", w.inp.query(), w.inp.replText())
	}
	s.chord('f', 0) // cmd-F: the keys back to find, its text selected
	if w.inp.onRepl || !w.inp.repl {
		t.Fatal("cmd-F with replace open")
	}
	s.press(port.KeyEscape, 0)

	// a selection seeds find, and the keys go to replace, which keeps the
	// last replacement
	w.cur.ed.SelectRange(s.h, 0, 5)
	w.Run(s.h, CmdReplace)
	if w.inp.query() != "alpha" || !w.inp.onRepl || w.inp.ed.Text() != "B" {
		t.Fatalf("query %q on replace %v replacement %q", w.inp.query(), w.inp.onRepl, w.inp.ed.Text())
	}
	s.press(port.KeyEscape, 0)

	// another kind open: replace takes its place
	s.chord('p', 0)
	w.Run(s.h, CmdReplace)
	if w.inp == nil || w.inp.kind != inputFind || !w.inp.repl {
		t.Fatal("replace over quick open")
	}
}

// P2: the review pane refuses, in one sentence, and changes nothing.
func TestReplaceReviewPaneRefused(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('R', port.ModAlt)
	s.frame()
	if w.Focus() != "review" {
		t.Fatalf("focus %q", w.Focus())
	}
	if w.Run(s.h, CmdReplace); w.inp != nil || w.Message() != replaceNotHere {
		t.Fatalf("open %v said %q", w.inp != nil, w.Message())
	}
}

// P1: enter replaces the current match and selects the next; replace all
// is one undo step; the count.
func TestReplaceOneThenAll(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.openRepl("beta", "B")
	if got := w.FindCount(); got != "1 of 3" {
		t.Fatal(got)
	}
	s.press(port.KeyEnter, 0)
	if w.Text() != "alpha B\ngamma beta\nbeta delta\n" || w.FindCount() != "1 of 2" || s.selS() != "14-18" {
		t.Fatalf("one: %q %q sel %s", w.Text(), w.FindCount(), s.selS())
	}
	s.frame()
	s.replAll()
	if w.Text() != "alpha B\ngamma B\nB delta\n" || w.FindCount() != "replaced 2" {
		t.Fatalf("all: %q %q", w.Text(), w.FindCount())
	}
	if n := humanGroups(w.cur.doc); n != 2 {
		t.Fatalf("%d undo groups, want 2 (one, then all)", n)
	}
	s.press(port.KeyEscape, 0)
	s.frame() // painted whole: one press (R60c)
	s.chord('z', 0)
	if w.Text() != "alpha B\ngamma beta\nbeta delta\n" {
		t.Fatalf("one undo: %q", w.Text())
	}
	s.frame()
	s.chord('z', port.ModShift)
	if w.Text() != "alpha B\ngamma B\nB delta\n" {
		t.Fatalf("redo: %q", w.Text())
	}
}

// Nothing changes that the person has not been shown: a current match the
// latest frame did not paint is shown first; enter held before a frame
// replaces once.
func TestReplaceShowsFirst(t *testing.T) {
	text := strings.Repeat("filler\n", 300) + "needle\n" + strings.Repeat("filler\n", 300) + "needle\n" + strings.Repeat("filler\n", 300)
	w, s := newFind(t, map[string]string{"a.go": text})
	s.chord('f', 0)
	s.typ("needle")
	w.Run(s.h, CmdReplace)
	s.typ("pin") // no frame since the query: line 300 never painted
	s.press(port.KeyEnter, 0)
	if w.Text() != text || s.selS() != fmt.Sprintf("%d-%d", 2100, 2106) {
		t.Fatalf("unseen replaced: changed %v sel %s", w.Text() != text, s.selS())
	}
	s.frame()
	s.press(port.KeyEnter, 0) // painted: replaced
	s.press(port.KeyEnter, 0) // key repeat, no frame: the next, 300 lines down, is shown, not replaced
	s.press(port.KeyEnter, 0)
	if got := strings.Count(w.Text(), "pin\n"); got != 1 || w.FindCount() != "1 of 1" || s.selS() != "4204-4210" {
		t.Fatalf("%d replaced, count %q, sel %s", got, w.FindCount(), s.selS())
	}
	s.frame()
	s.press(port.KeyEnter, 0)
	if strings.Count(w.Text(), "needle") != 0 || w.FindCount() != "no matches" {
		t.Fatalf("count %q", w.FindCount())
	}
	s.press(port.KeyEnter, 0) // none left: nothing
}

// The edges: 0, 1 and 1000 matches, touching matches, a replacement that
// holds the query, empty, non-ASCII, CRLF, the case rule.
func TestReplaceAllEdges(t *testing.T) {
	for _, c := range []struct{ text, q, r, want, count string }{
		{abc, "zeta", "Z", abc, "no matches"},
		{abc, "delta", "D", "alpha beta\ngamma beta\nbeta D\n", "replaced 1"},
		{strings.Repeat("ab ", 1000), "ab", "c", strings.Repeat("c ", 1000), "replaced 1000"},
		{"aaaa\n", "aa", "b", "bb\n", "replaced 2"},
		{"a a a\n", "a", "aa", "aa aa aa\n", "replaced 3 · 1 of 6"},
		{abc, "beta", "", "alpha \ngamma \n delta\n", "replaced 3"},
		{"École école ECOLE\n", "école", "lycée", "lycée lycée ECOLE\n", "replaced 2"},
		{"東京 🙂 東京🙂\n", "京🙂", "x", "東京 🙂 東x\n", "replaced 1"},
		{"beta\r\nbeta\r\nx\r\n", "beta", "gamma", "gamma\r\ngamma\r\nx\r\n", "replaced 2"},
		{"Beta beta BETA\n", "Beta", "X", "X beta BETA\n", "replaced 1"},
		{"beta beta BETA\n", "beta", "X", "X X X\n", "replaced 3"},
	} {
		w, s := newFind(t, map[string]string{"a.go": c.text})
		s.openRepl(c.q, c.r)
		s.replAll()
		if w.Text() != c.want || w.FindCount() != c.count {
			t.Errorf("%q -> %q in %q: got %q, count %q (want %q)", c.q, c.r, c.text, w.Text(), w.FindCount(), c.count)
		}
		if n := humanGroups(w.cur.doc); c.want != c.text && n != 1 {
			t.Errorf("%q: %d undo groups", c.q, n)
		}
	}
}

// A line break pasted into either line is refused in one sentence (it
// would split a CRLF or put lines into a one-line replace).
func TestReplaceLineBreaksRefused(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "a\r\nb\r\n"})
	s.openRepl("a", "")
	s.w.Event(s.h, port.PasteEvent{Text: "x\ny"})
	s.frame()
	s.replAll()
	s.press(port.KeyEnter, 0)
	if w.Text() != "a\r\nb\r\n" || !strings.Contains(w.Message(), "line break") {
		t.Fatalf("%q, said %q", w.Text(), w.Message())
	}
}

// R110: replace all with matches off screen; esc; the first cmd-Z undoes all
// of it; the first cmd-shift-Z redoes all of it.
func TestReplaceUndoOutOfSight(t *testing.T) {
	text := "beta top\n" + strings.Repeat("filler\n", 400) + "beta bottom\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	s.openRepl("beta", "B")
	s.replAll()
	want := strings.ReplaceAll(text, "beta", "B")
	if w.Text() != want {
		t.Fatal(w.Text())
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	s.chord('z', 0)
	if w.Text() != text {
		t.Fatalf("first cmd-Z did not undo replace all: %q", w.Text()[:20])
	}
	s.frame()
	s.chord('z', port.ModShift)
	if w.Text() != want {
		t.Fatal("first cmd-shift-Z did not redo replace all")
	}
}

// An agent's edit between find and replace: what is there now is replaced,
// and nothing the agent made unlike the query.
func TestReplaceAfterAgentEdit(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.openRepl("beta", "B")
	if _, err := w.cur.ed.AgentReplace(0, 0, "beta\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.cur.ed.AgentReplace(22, 26, "BETX"); err != nil { // was gamma's beta
		t.Fatal(err)
	}
	s.replAll()
	if got, want := w.Text(), "B\nalpha B\ngamma BETX\nB delta\n"; got != want || w.FindCount() != "replaced 3" {
		t.Fatalf("%q %q", got, w.FindCount())
	}
}

// P2: in a multibuffer only what the excerpts show; one undo group per
// file; how many in how many files.
func TestReplaceMultibuffer(t *testing.T) {
	b := "one\nbeta two\nthree\nbeta four\nbeta hidden\n"
	files := map[string]string{"a.go": abc, "b.go": b, "c.go": "x\nx\nbeta\n"}
	w, s := newFind(t, files)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:2-2", "c.go:3-3", "b.go:4-4"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.chord('\\', port.ModAlt)
	s.chord('\\', port.ModAlt)
	s.frame()
	s.openRepl("beta", "B")
	docs := map[string]*view.Document{}
	for _, p := range w.inp.find.parts {
		docs[w.listResults().m.PathOf(p.id)] = p.doc
	}
	s.replAll()
	if got := w.FindCount(); got != "replaced 3 in 2 files" {
		t.Fatalf("count %q", got)
	}
	bt, ct := docs["b.go"].Buf.Snapshot().Text().String(), docs["c.go"].Buf.Snapshot().Text().String()
	if bt != "one\nB two\nthree\nB four\nbeta hidden\n" || ct != "x\nx\nB\n" {
		t.Fatalf("b %q c %q", bt, ct)
	}
	if humanGroups(docs["b.go"]) != 1 || humanGroups(docs["c.go"]) != 1 {
		t.Fatalf("groups b %d c %d", humanGroups(docs["b.go"]), humanGroups(docs["c.go"]))
	}
	if w.Text() != abc {
		t.Fatal("the file pane's file changed")
	}
	// one by one: enter in an excerpt
	s.press(port.KeyEscape, 0)
	s.frame()
	presses := 0 // each file's group: shown (R52 two-press where unseen), then undone; frames between
	for ; presses < 8 && docs["b.go"].Buf.Snapshot().Text().String() != b; presses++ {
		s.chord('z', 0)
		s.frame()
	}
	t.Logf("undo of both files' groups: %d presses", presses)
	if docs["c.go"].Buf.Snapshot().Text().String() != "x\nx\nbeta\n" {
		t.Fatalf("undo: c %q", docs["c.go"].Buf.Snapshot().Text().String())
	}
	if docs["b.go"].Buf.Snapshot().Text().String() != b {
		t.Fatalf("undo: b %q", docs["b.go"].Buf.Snapshot().Text().String())
	}
	s.openRepl("beta", "B")
	s.press(port.KeyEnter, 0)
	s.frame()
	s.press(port.KeyEnter, 0)
	if got := docs["b.go"].Buf.Snapshot().Text().String() + docs["c.go"].Buf.Snapshot().Text().String(); strings.Count(got, "B") != 2 || !strings.Contains(got, "beta hidden") {
		t.Fatalf("one by one: %q", got)
	}
}

// R84: a comment whose range the replace does not touch keeps it; one it
// overlaps ends as it does when the person types the same over that text.
func TestReplaceKeepsComments(t *testing.T) {
	add := func(w *Workspace, a, b int) {
		snap := w.cur.doc.Buf.Snapshot()
		if _, err := w.cfg.Book.Add("a.go", comments.Selection{Rev: uint64(snap.Rev()), Start: a, End: b, Quote: snap.Text().Slice(a, b).String()}, "c", comments.Human); err != nil {
			t.Fatal(err)
		}
		w.bookChanged()
	}
	w, s := newFind(t, map[string]string{"a.go": abc})
	add(w, 11, 16) // "gamma", beside a match
	add(w, 6, 10)  // "beta": replaced
	s.frame()
	before := fmt.Sprint(w.CommentRanges())
	s.openRepl("beta", "XY")
	s.replAll()
	s.frame()

	w2, s2 := newFind(t, map[string]string{"a.go": abc}) // the same, typed
	add(w2, 11, 16)
	add(w2, 6, 10)
	s2.frame()
	for _, at := range []int{22, 17, 6} {
		w2.cur.ed.SelectRange(s2.h, at, at+4)
		s2.typ("XY")
	}
	s2.frame()
	if w.Text() != w2.Text() {
		t.Fatalf("%q vs typed %q", w.Text(), w2.Text())
	}
	got, typed := fmt.Sprint(w.CommentRanges()), fmt.Sprint(w2.CommentRanges())
	if got != typed || !strings.Contains(got, "[9 14]") {
		t.Fatalf("ranges %s (before %s), typed %s", got, before, typed)
	}
}

// The box's two lines at 320 px and at 32 pt: both fields and "all" have
// room; the count is painted.
func TestReplaceNarrow(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.openRepl("beta", "B")
	for _, size := range []float32{13, 32} {
		w.codeSize = size
		for _, width := range []float32{1100, 320} {
			s.size.X = width
			s.frame()
			if w.lay.inputText.Dx() < w.th.Space.Side || w.lay.inputOther.Dx() < w.th.Space.Side || w.lay.inputAll.Dx() <= 0 {
				t.Fatalf("size %v width %v: lines %v %v all %v", size, width, w.lay.inputText, w.lay.inputOther, w.lay.inputAll)
			}
			if w.lay.inputOther.Max.Y > w.lay.inputBox.Max.Y || w.lay.inputText.Max.Y > w.lay.inputBox.Max.Y {
				t.Fatalf("a line out of the box: %v %v in %v", w.lay.inputText, w.lay.inputOther, w.lay.inputBox)
			}
			if p := strings.Join(s.c.texts, "|"); size == 13 && !strings.Contains(p, "1 of 3") {
				t.Fatalf("width %v: %q", width, p)
			}
		}
	}
	// a click on "all" replaces all; a click on the find line gives it the keys
	s.frame()
	a := w.lay.inputAll
	s.click(port.Point{X: (a.Min.X + a.Max.X) / 2, Y: (a.Min.Y + a.Max.Y) / 2}, 1)
	if w.Text() != "alpha B\ngamma B\nB delta\n" {
		t.Fatalf("click on all: %q", w.Text())
	}
	o := w.lay.inputOther
	s.click(port.Point{X: o.Min.X + 2, Y: (o.Min.Y + o.Max.Y) / 2}, 1)
	if w.inp == nil || w.inp.onRepl {
		t.Fatal("a click on the find line")
	}
}

// 10 MB, 200,000 matches: replace all in one frame's budget is not asked;
// under 200 ms is.
func TestReplaceAllBig(t *testing.T) {
	loadbudget.Watch(t)
	line := "a quick fox, a lazy dog and a needle sit by it.\n"
	var b strings.Builder
	for range 10 << 20 / len(line) {
		b.WriteString(line)
	}
	text := b.String()
	if testing.Short() {
		text = text[:len(text)/10]
	}
	w, s := newFind(t, map[string]string{"a.go": text})
	s.openRepl("needle", "pin")
	t0 := time.Now()
	s.replAll()
	d := time.Since(t0)
	t.Logf("%d bytes: replace all %v, %s", len(text), d, w.FindCount())
	if strings.Contains(w.Text(), "needle") {
		t.Fatal("a needle left")
	}
	if !testing.Short() && d > loadbudget.Budget(200*time.Millisecond) {
		t.Fatalf("replace all took %v", d)
	}
}

// Keys before any frame: cmd-F, the query, the replace key, the
// replacement and replace all, none painted between.
func TestReplaceBeforeFrames(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('f', 0)
	s.typ("beta")
	w.Run(s.h, CmdReplace)
	s.typ("Bx")
	s.press(port.KeyBackspace, 0)
	s.replAll()
	if w.Text() != "alpha B\ngamma B\nB delta\n" || w.FindCount() != "replaced 3" {
		t.Fatalf("%q %q", w.Text(), w.FindCount())
	}
	s.press(port.KeyEscape, 0)
	w.Run(s.h, CmdReplace) // the last replacement kept
	if w.inp.replText() != "B" {
		t.Fatalf("kept %q", w.inp.replText())
	}
}

// A match far right on a long line is shown first (Jump scrolls sideways),
// then the next enter after a frame replaces it: showing never loops.
func TestReplaceLongLineShownThenReplaced(t *testing.T) {
	text := "start " + strings.Repeat("x ", 20000) + "beta end\nbeta\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	s.openRepl("beta", "B")
	s.frame()
	if w.cur.ed.SeenRange(40006, 40010) {
		s.press(port.KeyEnter, 0) // shown by the query's reveal already
	} else {
		s.press(port.KeyEnter, 0) // shows
		if w.Text() != text {
			t.Fatal("replaced unseen")
		}
		s.frame()
		s.press(port.KeyEnter, 0)
	}
	if !strings.Contains(w.Text(), "x B end") {
		t.Fatalf("not replaced after it was shown: count %q", w.FindCount())
	}
	s.frame()
	s.press(port.KeyEnter, 0) // the next line's: shows (it was off to the left) or replaces
	s.frame()
	s.press(port.KeyEnter, 0)
	if strings.Contains(w.Text(), "beta") {
		t.Fatalf("the second never replaced: %q", w.FindCount())
	}
}
