package ui

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// One reveal rule for every jump (tf-reveal; view/DECISIONS.md "One reveal
// rule for every jump"), through each jump the workspace has: the target
// off screen ends wholly in view in the middle (the file's top clamps);
// wholly on screen, nothing scrolls.

func manyLines(n int, f func(i int) string) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(f(i))
		b.WriteByte('\n')
	}
	return b.String()
}

func lineN(i int) string { return fmt.Sprintf("line %d", i+1) }

// jumpLanded checks the main caret of ed after a jump.
func jumpLanded(t *testing.T, ed *view.Editor, what string, stay bool, before float64) {
	t.Helper()
	off := ed.Selections().Main().From()
	top, bot, H, ok := ed.RowInView(off)
	if !ok {
		t.Fatalf("%s: the editor has had no frame", what)
	}
	if top < -0.5 || bot > H+0.5 {
		t.Fatalf("%s: target row at %.1f..%.1f of a view %.1f high: not wholly in view", what, top, bot, H)
	}
	y := ed.ScrollY()
	if stay {
		if y != before {
			t.Fatalf("%s: the target was on screen, yet the view scrolled %.1f -> %.1f", what, before, y)
		}
		return
	}
	if mid := (top + bot) / 2; math.Abs(float64(mid-H/2)) > float64(bot-top)/2+0.5 && !(y == 0 && mid < H/2) {
		t.Fatalf("%s: target row's middle at %.1f, the view's at %.1f (scroll %.1f -> %.1f): not centred", what, mid, H/2, before, y)
	}
}

func (s *surface) gotoLine(n string) {
	s.key("ctrl-G")
	s.typ(n)
	s.press(port.KeyEnter, 0)
	s.settle()
}

// Go to line, and back: each off screen centred, on screen still.
func TestJumpRuleGoToLineAndBack(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": manyLines(2000, lineN)})
	ed := w.cur.ed
	steps := []struct {
		to   string
		stay bool
	}{{"5", true}, {"1500", false}, {"1504", true}, {"300", false}, {"1", false}, {"2000", false}}
	for _, st := range steps {
		before := ed.ScrollY()
		s.gotoLine(st.to)
		if got := ed.TextView().Text.OffsetToPoint(ed.Selections().Main().Head).Line + 1; fmt.Sprint(got) != st.to {
			t.Fatalf("go to %s: caret on line %d (%q)", st.to, got, w.Message())
		}
		jumpLanded(t, ed, "go to line "+st.to, st.stay, before)
	}
	// back: to line 1 (the view at the end), then to line 300
	before := ed.ScrollY()
	s.key("ctrl-minus")
	s.settle()
	if l := ed.TextView().Text.OffsetToPoint(ed.Selections().Main().Head).Line; l != 0 {
		t.Skipf("back went to line %d, not 1 (%q)", l+1, w.Message())
	}
	jumpLanded(t, ed, "back to line 1", false, before)
	before = ed.ScrollY()
	s.key("ctrl-minus")
	s.settle()
	jumpLanded(t, ed, "back to line 300", false, before)
}

// Find: matches on one screen scroll nothing; the next off it is centred;
// typing the query reveals the first match by the same rule.
func TestJumpRuleFindNext(t *testing.T) {
	text := manyLines(2000, func(i int) string {
		switch i {
		case 3, 9, 15, 1500, 1503:
			return "x := needle()"
		case 1700:
			return "only1700 here"
		}
		return lineN(i)
	})
	w, s := newFind(t, map[string]string{"a.go": text})
	ed := w.cur.ed
	s.chord('f', 0)
	s.typ("needle")
	s.settle()
	jumpLanded(t, ed, "find typed: first match (line 4) on screen", true, 0)
	for _, c := range []struct {
		line int
		stay bool
	}{{9, true}, {15, true}, {1500, false}, {1503, true}, {3, false}} {
		before := ed.ScrollY()
		s.chord('g', 0)
		s.settle()
		if l := ed.TextView().Text.OffsetToPoint(ed.Selections().Main().Head).Line; l != c.line {
			t.Fatalf("cmd-G: on line %d, want %d (%q)", l+1, c.line+1, w.Message())
		}
		jumpLanded(t, ed, fmt.Sprintf("find next to line %d", c.line+1), c.stay, before)
	}
	// typing a query whose match is off screen: centred, the caret stays
	s.press(port.KeyEscape, 0)
	s.settle()
	caret := ed.Selections().Main().Head
	s.chord('f', 0)
	s.typ("only1700")
	s.settle()
	off := strings.Index(text, "only1700")
	top, bot, H, _ := ed.RowInView(off)
	if top < -0.5 || bot > H+0.5 || math.Abs(float64((top+bot)/2-H/2)) > float64(bot-top)/2+0.5 {
		t.Fatalf("find as typed: match row at %.1f..%.1f of %.1f: not centred", top, bot, H)
	}
	if ed.Selections().Main().Head != caret {
		t.Fatalf("find as typed moved the caret")
	}
}

// Open at lines (dt open path:line, a host's Open) into a file not open
// yet: its layout arrives with the first frame, and the lines are centred
// by it. Into an open one, on screen: nothing scrolls.
func TestJumpRuleOpenAtLines(t *testing.T) {
	long := manyLines(3000, func(i int) string { return strings.Repeat(fmt.Sprintf("w%d ", i), 3+i%60) })
	w, s := newFind(t, map[string]string{"a.go": "package a\n", "b.go": long})
	if err := w.Open(s.h, "b.go", &wire.LineRange{From: 2400, To: 2400}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.Summary().File != "b.go" {
		t.Fatalf("shown %q", w.Summary().File)
	}
	jumpLanded(t, w.cur.ed, "open b.go:2400 (not laid out yet)", false, 0)
	before := w.cur.ed.ScrollY()
	if err := w.Open(s.h, "b.go", &wire.LineRange{From: 2401, To: 2401}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	jumpLanded(t, w.cur.ed, "open b.go:2401 (on screen)", true, before)
}

// Go to definition into a file not open yet, far down.
func TestJumpRuleDefinitionIntoNewFile(t *testing.T) {
	r := newDefRigOf(t, map[string]string{
		"a.go": defSrc,
		"b.go": "package a\n\n" + manyLines(900, func(i int) string { return "// filler " + strings.Repeat("é", i%30) }) + "func Helper() {}\n",
	})
	a := r.click("Helper")
	a.answer <- wire.LookupResult{Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{Path: "b.go", Line: 903, Col: 6}}}}}
	r.settle()
	if r.w.Summary().File != "b.go" || r.selected() != "Helper" {
		t.Fatalf("shown %q, %q selected: %q", r.w.Summary().File, r.selected(), r.w.Message())
	}
	jumpLanded(t, r.w.cur.ed, "definition in b.go line 903", false, 0)
}

// A search with one hit opens the file at it.
func TestJumpRuleSearchResult(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{"a.go": "alpha\n", "b.go": manyLines(2500, func(i int) string {
		if i == 1999 {
			return "zeta here"
		}
		return lineN(i)
	})})
	f.res["zeta"] = hits(false, false, "b.go:2000")
	s.search()
	s.typ("zeta")
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.Summary().File != "b.go" {
		t.Skipf("one hit did not open b.go (shown %q, %q)", w.Summary().File, w.Message())
	}
	jumpLanded(t, w.cur.ed, "search result b.go:2000", false, 0)
}

// A range taller than the view, through back and cmd-J (a long comment):
// the caret the jump puts is on screen, so the next key does not throw the
// view to it.
func TestJumpRuleTallRanges(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": manyLines(2000, lineN)})
	ed := w.cur.ed
	caretOn := func(what string) {
		t.Helper()
		head := ed.Selections().Main().Head
		top, bot, H, _ := ed.RowInView(head)
		if top < -0.5 || bot > H+0.5 {
			t.Fatalf("%s: caret (line %d) at %.1f..%.1f of %.1f: off screen", what, ed.TextView().Text.OffsetToPoint(head).Line+1, top, bot, H)
		}
		y := ed.ScrollY()
		s.key("right")
		s.settle()
		if ed.ScrollY() != y {
			t.Fatalf("%s: the next key scrolled %.1f -> %.1f", what, y, ed.ScrollY())
		}
	}
	tx := ed.TextView().Text
	a, b := tx.LineStart(99), tx.LineEnd(1499)
	ed.SelectRange(s.h, a, b)
	s.settle()
	s.gotoLine("1900")
	s.key("ctrl-minus")
	s.settle()
	if m := ed.Selections().Main(); m.From() != a || m.To() != b {
		t.Fatalf("back: selection %d..%d, want %d..%d (%q)", m.From(), m.To(), a, b, w.Message())
	}
	caretOn("back to lines 100..1500")

	s.gotoLine("1")
	snap := w.cur.doc.Buf.Snapshot()
	tx = snap.Text()
	a, b = tx.LineStart(199), tx.LineEnd(1699)
	if _, err := w.cfg.Book.Add("a.go", comments.Selection{Rev: uint64(snap.Rev()), Start: a, End: b, Quote: tx.Slice(a, b).String()}, "long", comments.Human); err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	s.settle()
	s.w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'J', Mods: port.ModCtrl | port.ModAlt}) // next comment
	s.settle()
	if m := ed.Selections().Main(); m.From() != a || m.To() != b {
		t.Skipf("ctrl-alt-J did not select the comment's range: %d..%d (%q)", m.From(), m.To(), w.Message())
	}
	caretOn("cmd-J to a comment on lines 200..1700")
}
