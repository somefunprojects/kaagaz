package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Everything is a tab, job E: results to the other side. A test or more
// per promise of the brief, with its attacks.

// tabsERig is a def rig with Helper defined in b.go and c.go (c.go's line
// says "// c"), side by side room.
func tabsERig(t *testing.T, width float32) *defRig {
	long := strings.Repeat("// more\n", 300)
	r := newDefRigOf(t, map[string]string{
		"a.go": defSrc + long,
		"b.go": "package a\n\nfunc Helper() {}\n",
		"c.go": "package b\n\nfunc Helper() {} // c\n",
		"d.go": "package a\n",
		"e.go": "package a\n\nfunc Other() {}\n",
		"f.go": "package b\n\nfunc Other() {}\n",
	})
	r.size.X = width
	r.frame()
	return r
}

// lookUp puts ed's caret on name (its second letter) and presses the definition key (F12);
// the lookup answers with b.go and c.go (Other: e.go and f.go). It
// returns the caret.
func (r *defRig) lookUp(ed *view.Editor, name string) int {
	r.t.Helper()
	at := strings.Index(ed.Text(), name) + 1
	ed.SelectRange(r.h, at, at)
	r.frame()
	r.key("F12") // the definition key (standalone, R86)
	ans := defAt("b.go", "c.go")
	if name == "Other" {
		ans = defAt("e.go", "f.go")
	}
	r.waitAsked(name).answer <- ans
	r.settle()
	return at
}

// 1, 3: several answers asked in the second side open in the first (the
// other), with the keys; the side read keeps its tab, caret and top line;
// esc and cmd-alt-\ go back to it. The reader's side holds the review
// behind the view read.
func TestTabsELookupOpensInTheOtherSide(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	a := w.tabs["a.go"]
	r.key("cmd-\\") // a.go's second view, right (beside the review), with the keys
	right := w.viewIn(a, paneRight)
	if right == nil || w.kside != paneRight {
		t.Fatalf("no second view: %q | %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
	at := r.lookUp(right.ed, "Helper")
	top := right.ed.TopLine()
	if v := w.sides[paneLeft].cur; v.kind != kindResults || v.res.title != "Helper" || w.kside != paneLeft || w.Focus() != "results" {
		t.Fatalf("results asked right: L %q R %q, keys side %d %q (%q)", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside, w.Focus(), w.Message())
	}
	if w.sides[paneRight].cur != right || right.ed.Selections().Main().Head != at || right.ed.TopLine() != top {
		t.Fatal("the side read changed")
	}
	r.key("esc")
	if w.kside != paneRight || w.Focus() != "file" || w.cur.ed != right.ed || right.ed.Selections().Main().Head != at {
		t.Fatalf("esc: keys side %d %q", w.kside, w.Focus())
	}
	r.key("cmd-alt-\\")
	r.key("cmd-alt-\\")
	if w.kside != paneRight || w.cur.ed != right.ed {
		t.Fatalf("cmd-alt-\\ twice: keys side %d", w.kside)
	}
	// another lookup from the first side: to the second, over the view read before
	r.key("cmd-alt-\\")
	r.key("cmd-shift-[")
	if w.Focus() != "file" || w.kside != paneLeft {
		t.Fatalf("a.go left: %q", w.Focus())
	}
	r.lookUp(w.cur.ed, "Other")
	if v := w.sides[paneRight].cur; v.kind != kindResults || v.res.title != "Other" || w.kside != paneRight || len(w.results()) != 2 || w.sides[paneLeft].cur.kind != kindFile {
		t.Fatalf("another from the left: L %q R %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
}

// 1, 2: with one side the editor makes the other: right where both halves
// keep 80 columns, else below (newSide, job D's rule). The
// same lookup again refocuses its tab; another joins it in that side.
func TestTabsEOneSideMakesTheOther(t *testing.T) {
	for _, c := range []struct {
		name   string
		width  float32
		bigger float32
		bottom bool
	}{{"wide", 2000, 0, false}, {"narrow", 900, 0, true}} { // the test shaper is 8 px a column at any size: the text size is roomRight's (job D)
		t.Run(c.name, func(t *testing.T) {
			r := tabsERig(t, c.width)
			w := r.w
			if c.bigger > 0 {
				th := w.Theme()
				th.Code.Size += c.bigger
				w.SetTheme(th)
				r.settle()
			}
			r.key("cmd-alt-R")
			r.key("cmd-W") // the review closed: one side
			if w.twoSides() {
				t.Fatal("two sides")
			}
			at := r.lookUp(w.cur.ed, "Helper")
			if !w.twoSides() || w.bottom != c.bottom || sideTitles(w, paneRight) != "Helper" || w.kside != paneRight || sideTitles(w, paneLeft) != "a.go" {
				t.Fatalf("bottom %v: L %q R %q keys %d", w.bottom, sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
			}
			first := w.sides[paneRight].cur
			r.key("esc")
			if w.kside != paneLeft || w.cur.ed.Selections().Main().Head != at {
				t.Fatal("esc: not back in a.go")
			}
			r.lookUp(w.cur.ed, "Helper") // the same again: its tab, refreshed
			if sideTitles(w, paneRight) != "Helper" || w.sides[paneRight].cur != first || w.kside != paneRight {
				t.Fatalf("again: R %q", sideTitles(w, paneRight))
			}
			r.key("esc")
			r.lookUp(w.cur.ed, "Other") // another: joins
			if sideTitles(w, paneRight) != "Helper Other" || w.listResults().title != "Other" || w.kside != paneRight || sideTitles(w, paneLeft) != "a.go" {
				t.Fatalf("another: L %q R %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
			}
		})
	}
}

// 2, 3 (round 1 ruling (b)): the same lookup whose tab is in the reader's
// side, behind the tab read: the tab moves to the other side, as it is,
// and is shown there with the keys; the side read keeps its tab and caret;
// esc returns there.
func TestTabsESameLookupBehindTheReader(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	r.lookUp(w.cur.ed, "Helper")
	r.key("ctrl-cmd-left") // the Helper tab to the first side, shown there
	if sideTitles(w, paneLeft) != "a.go Helper" || w.sides[paneLeft].cur.kind != kindResults {
		t.Fatalf("moved: L %q R %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
	tab := w.sides[paneLeft].cur
	r.key("cmd-shift-[") // a.go
	at := r.lookUp(w.cur.ed, "Helper")
	if v := w.sides[paneRight].cur; v != tab || len(w.results()) != 1 || w.kside != paneRight || sideTitles(w, paneLeft) != "a.go" {
		t.Fatalf("moved again: L %q R %q keys %d", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
	}
	if v := w.sides[paneLeft].cur; v.kind != kindFile || v.ed.Selections().Main().Head != at {
		t.Fatal("the side read changed")
	}
	r.key("esc")
	if w.kside != paneLeft || w.cur.path != "a.go" {
		t.Fatalf("esc: keys %d", w.kside)
	}
}

// Round 1 ruling (c): the reader is the side with the keys as the answer
// lands, and each ask records it. Two views of a.go: the same lookup from
// the left, then from the right (its tab behind the right view: it moves
// left); enter and esc go to the right, the latest asker's; a different
// lookup from the right joins the results on the left.
func TestTabsELatestAskerTwoViews(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	a := w.tabs["a.go"]
	r.key("cmd-\\")
	right, left := w.viewIn(a, paneRight), w.viewIn(a, paneLeft)
	r.key("cmd-alt-\\") // keys left
	r.lookUp(left.ed, "Helper")
	res := w.sides[paneRight].cur
	if res.kind != kindResults || res.res.from != paneLeft {
		t.Fatalf("first: R %q", sideTitles(w, paneRight))
	}
	r.key("esc")
	r.key("cmd-alt-\\")
	for w.sides[paneRight].cur != right {
		r.key("cmd-shift-[")
	}
	at := r.lookUp(right.ed, "Helper")
	if w.sides[paneLeft].cur != res || w.kside != paneLeft || w.sides[paneRight].cur != right || res.res.from != paneRight {
		t.Fatalf("again from the right: L %q R %q keys %d", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
	}
	r.key("esc")
	if w.kside != paneRight || w.cur.ed != right.ed || right.ed.Selections().Main().Head != at {
		t.Fatalf("esc: keys %d", w.kside)
	}
	r.key("cmd-alt-\\")
	if err := w.MultibufferGoTo(r.h, "// c"); err != nil {
		t.Fatal(err)
	}
	if !w.Run(r.h, CmdMbEnter) {
		t.Fatalf("no enter: %q", w.Message())
	}
	r.settle()
	if w.kside != paneRight || w.cur.path != "c.go" || w.sides[paneLeft].cur != res {
		t.Fatalf("enter: L %q R %q keys %d %q", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside, w.cur.path)
	}
	w.Run(r.h, CmdMbBack) // back (its standalone key is the keys stream's)
	r.settle()
	r.key("esc")
	for w.sides[paneRight].cur != right {
		r.key("cmd-shift-[")
	}
	r.lookUp(right.ed, "Other")
	if sideTitles(w, paneLeft) != "a.go Helper Other" || w.kside != paneLeft || w.sides[paneRight].cur != right {
		t.Fatalf("another from the right: L %q R %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
}

// Ruling (c) with R72: a lookup asked in the right, then a click into the
// left while it is pending (a press does not drop it): the list opens on
// the right, beside where he now reads; a key instead drops it.
func TestTabsEPendingThenClickElsewhere(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	a := w.tabs["a.go"]
	r.key("cmd-\\") // a.go's second view right, keys right
	right := w.viewIn(a, paneRight)
	at := strings.Index(right.ed.Text(), "Helper") + 1
	right.ed.SelectRange(r.h, at, at)
	r.frame()
	r.key("F12")
	ask := r.waitAsked("Helper")
	p := w.lay.body[paneLeft].Min
	r.press(port.Point{X: p.X + 120, Y: p.Y + 40}, 0) // a click into the left view
	r.frame()
	if w.kside != paneLeft {
		t.Fatalf("the click: keys %d", w.kside)
	}
	ask.answer <- defAt("b.go", "c.go")
	r.settle()
	if v := w.sides[paneRight].cur; v.kind != kindResults || w.kside != paneRight || w.sides[paneLeft].cur.kind != kindFile || v.res.from != paneLeft {
		t.Fatalf("landed: L %q R %q keys %d (%q)", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside, w.Message())
	}
}

// 4: a file entered from the results opens in the side asked from, even
// one the results' side holds as a tab (a second view, there); back
// shows the results again with the keys.
func TestTabsEEnterLandsInTheReadersSide(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	if err := w.Open(r.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.key("ctrl-cmd-right") // c.go to the second side
	r.key("cmd-alt-\\")     // a.go, left
	if sideTitles(w, paneRight) != "Review c.go" || w.cur.path != "a.go" || w.kside != paneLeft {
		t.Fatalf("set up: L %q R %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
	r.lookUp(w.cur.ed, "Helper")
	res := w.sides[paneRight].cur
	if res.kind != kindResults || w.kside != paneRight {
		t.Fatalf("results: R %q", sideTitles(w, paneRight))
	}
	if err := w.MultibufferGoTo(r.h, "// c"); err != nil {
		t.Fatal(err)
	}
	if !w.Run(r.h, CmdMbEnter) { // enter the excerpt's file
		t.Fatalf("no enter: %q", w.Message())
	}
	r.settle()
	if w.kside != paneLeft || w.cur.path != "c.go" || w.sides[paneLeft].cur.file != w.tabs["c.go"] || w.sides[paneRight].cur != res {
		t.Fatalf("entered: L %q R %q keys %d, %q", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside, w.cur.path)
	}
	if sel := w.cur.ed.Selections().Main(); !strings.HasPrefix(w.cur.doc.Buf.Snapshot().Text().String()[sel.Head:], "// c") {
		t.Fatal("not at the excerpt's caret")
	}
	w.Run(r.h, CmdMbBack) // back (its standalone key is the keys stream's)
	r.settle()
	if w.kside != paneRight || w.sides[paneRight].cur != res || w.Focus() != "results" {
		t.Fatalf("back: keys %d %q", w.kside, w.Focus())
	}
	if err := w.MultibufferGoTo(r.h, "Helper() {}"); err != nil { // b.go's, the first: no tab yet
		t.Fatal(err)
	}
	if !w.Run(r.h, CmdMbEnter) { // enter the excerpt's file
		t.Fatalf("no enter: %q", w.Message())
	}
	r.settle()
	if w.kside != paneLeft || w.cur.path != "b.go" || w.whereIs(w.fileTab(w.tabs["b.go"])) != paneLeft || w.sides[paneRight].cur != res {
		t.Fatalf("b.go entered: L %q R %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
}

// 2: a lookup from a results excerpt (dt show's Excerpts, right) joins
// the results in their side with the keys, asked from where they were
// (none: dt show's), so the code beside them stays.
func TestTabsEFromAnExcerpt(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	r.openMb("d.go:1-1", "a.go:1-6") // dt show's place: the second side
	shown := w.listResults()
	r.press(r.mbPoint("Helper"), port.ModCmd)
	r.waitAsked("Helper").answer <- defAt("b.go", "c.go")
	r.settle()
	if v := w.sides[paneRight].cur; v.kind != kindResults || v.res.title != "Helper" || w.kside != paneRight || w.listResults() != v.res ||
		w.whereIs(w.resultsTab(shown)) != paneRight || w.sides[paneLeft].cur.kind != kindFile || v.res.asked {
		t.Fatalf("from an excerpt: L %q R %q keys %d", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
	}
}

// 1: a search asked in the review (a list, right) opens in the other
// side and the keys go there, not back to the review.
func TestTabsEFromTheReview(t *testing.T) {
	w, s, f := newSearch(t)
	s.size = port.Point{X: 2000, Y: 1000}
	s.frame()
	searchHits(w, s, f, "beta")
	s.key("cmd-alt-R")
	s.searchFor("beta")
	if v := w.sides[paneLeft].cur; v.kind != kindResults || w.kside != paneLeft || w.Focus() != "results" || w.sides[paneRight].cur.kind != kindReview {
		t.Fatalf("from the review: L %q R %q keys %d %q", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside, w.Focus())
	}
	s.key("esc")
	if w.Focus() != "review" {
		t.Fatalf("esc: %q", w.Focus())
	}
}

// Narrow (one side at a time): the results' side is the one shown; esc
// shows the side read again, as it was.
func TestTabsENarrow(t *testing.T) {
	r := tabsERig(t, 220)
	w := r.w
	at := r.lookUp(w.cur.ed, "Helper")
	r.frame()
	if !visible(w.lay.body[paneRight]) || visible(w.lay.body[paneLeft]) || w.sides[paneRight].cur.kind != kindResults {
		t.Fatalf("narrow: L %v R %v", w.lay.body[paneLeft], w.lay.body[paneRight])
	}
	r.key("esc")
	r.frame()
	if !visible(w.lay.body[paneLeft]) || visible(w.lay.body[paneRight]) || w.cur.path != "a.go" || w.cur.ed.Selections().Main().Head != at {
		t.Fatal("esc: the side read is not shown again")
	}
}

// R72: a lookup the person moved on from (a key) opens nothing anywhere.
func TestTabsEMovedOnOpensNothing(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	at := strings.Index(w.cur.ed.Text(), "Helper") + 1
	w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	r.key("F12") // the definition key (standalone, R86)
	a := r.waitAsked("Helper")
	r.key("down")
	a.answer <- defAt("b.go", "c.go")
	r.settle()
	if len(w.results()) != 0 || sideTitles(w, paneRight) != "Review" || sideTitles(w, paneLeft) != "a.go" || w.kside != paneLeft {
		t.Fatalf("moved on: L %q R %q (%q)", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.Message())
	}
}

// 1: the search box's hits open in the other side from the one it was
// opened over; dt show's (Control.Show, no box) stay where job D puts them.
func TestTabsESearchToTheOtherSide(t *testing.T) {
	w, s, f := newSearch(t)
	s.size = port.Point{X: 2000, Y: 1000}
	s.frame()
	searchHits(w, s, f, "beta")
	s.key("cmd-\\") // a.go's second view right, with the keys
	right := w.sides[paneRight].cur
	s.searchFor("beta")
	if v := w.sides[paneLeft].cur; v.kind != kindResults || v.res.title != "beta" || w.kside != paneLeft || w.sides[paneRight].cur != right {
		t.Fatalf("search from the right: L %q R %q keys %d", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
	}
	s.key("esc")
	if w.kside != paneRight || w.cur.ed != right.ed {
		t.Fatal("esc: not back in the right view")
	}
	want := w.resultsSide() // job D's place, as before job E
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got := w.whereIs(w.resultsTab(w.listResults())); got != want || w.listResults().asked {
		t.Fatalf("OpenMultibuffer: side %d", got)
	}
}

// The Keys tab behind the file read (the reader's side), then shown in the
// other side: the results join the other side over it; esc comes back to
// a.go, the Keys tab still behind it.
func TestTabsEKeysTabEitherSide(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	r.key("cmd-shift-/") // the Keys tab over a.go, left
	if w.Focus() != "keys" || w.kside != paneLeft {
		t.Fatalf("keys tab: %q side %d", w.Focus(), w.kside)
	}
	r.key("cmd-shift-[") // a.go again, the Keys tab behind it
	if w.Focus() != "file" {
		t.Fatalf("a.go: %q", w.Focus())
	}
	at := r.lookUp(w.cur.ed, "Helper")
	if w.sides[paneRight].cur.kind != kindResults || w.sides[paneLeft].cur.kind != kindFile || w.kside != paneRight || w.sides[paneLeft].cur.ed.Selections().Main().Head != at {
		t.Fatalf("Keys tab behind the reader: L %v R %v", w.sides[paneLeft].cur.kind, w.sides[paneRight].cur.kind)
	}
	r.key("ctrl-cmd-left") // results to the first side, then the Keys tab to the second
	r.key("cmd-shift-[")
	for w.sides[paneLeft].cur.kind != kindKeys {
		r.key("cmd-shift-]")
	}
	r.key("ctrl-cmd-right")
	r.key("cmd-alt-\\")
	for w.sides[paneLeft].cur.kind != kindFile {
		r.key("cmd-shift-]")
	}
	if w.sides[paneRight].cur.kind != kindKeys || w.kside != paneLeft {
		t.Fatalf("set up: R %v keys %d", w.sides[paneRight].cur.kind, w.kside)
	}
	r.lookUp(w.cur.ed, "Other")
	if v := w.sides[paneRight].cur; v.kind != kindResults || v.res.title != "Other" || w.kside != paneRight || w.Focus() != "results" {
		t.Fatalf("over the Keys tab: R %v %q", v.kind, w.Focus())
	}
	r.key("esc")
	if w.kside != paneLeft || w.cur.path != "a.go" || w.Focus() != "file" {
		t.Fatalf("esc: %q", w.Focus())
	}
}
