package view

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// expandSteps expands from a caret at the first byte of mark (after skip
// bytes) until it fails, and checks every selection against want; then
// shrinks back through each, to the caret.
func expandSteps(t *testing.T, path, text, mark string, skip int, want ...string) {
	t.Helper()
	x := newHarness(t, text)
	x.doc.Path = path
	at := strings.Index(text, mark)
	if at < 0 {
		t.Fatalf("no %q", mark)
	}
	at += skip
	x.setSel(0, selection.Caret(at))
	var got []string
	for range len(want) + 1 {
		if x.doArgs("select.expand", Args{}) != Done {
			break
		}
		r := x.ed.Selections().Main()
		got = append(got, text[r.From():r.To()])
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("expand steps\n%q\nwant\n%q", got, want)
	}
	for i := len(want) - 2; i >= -1; i-- {
		if x.doArgs("select.shrink", Args{}) != Done {
			t.Fatalf("shrink %d failed", len(want)-1-i)
		}
		r := x.ed.Selections().Main()
		if i < 0 {
			if !r.Empty() || r.Head != at {
				t.Fatalf("shrunk back to %v, want the caret at %d", r, at)
			}
			continue
		}
		if g := text[r.From():r.To()]; g != want[i] {
			t.Fatalf("shrink to %q, want %q", g, want[i])
		}
	}
	if x.doArgs("select.shrink", Args{}) != Failed {
		t.Fatal("a shrink past the caret did something")
	}
}

func TestExpandCallWithString(t *testing.T) {
	text := `x := f(a, "b(c)", d)` + "\n"
	expandSteps(t, "a.go", text, "a,", 0, "a", `a, "b(c)", d`, `(a, "b(c)", d)`, `x := f(a, "b(c)", d)`, text)
	expandSteps(t, "a.go", text, "c)", 0, "c", "(c)", "b(c)", `"b(c)"`, `a, "b(c)", d`, `(a, "b(c)", d)`, `x := f(a, "b(c)", d)`, text)
	// a caret just after a name: the name (the call is no step: no parser)
	expandSteps(t, "a.go", text, "(a", 0, "f", `x := f(a, "b(c)", d)`, text)
	// a caret just before an opening bracket with no word: the pair (a
	// quote or bracket is no part of a punctuation run)
	p := "a + (b)\n"
	expandSteps(t, "a.go", p, "(b", 0, "(b)", "a + (b)", p)
	// punctuation next to a bracket is a run of its own: "!=" not "(!="
	q := "if (!=x) {}\n"
	expandSteps(t, "a.go", q, "=x", 0, "!=", "!=x", "(!=x)", "if (!=x) {}", q)
}

func TestExpandNestedBrackets(t *testing.T) {
	text := "v := m[k](g({x: [1, 2]}))\n"
	expandSteps(t, "a.go", text, "2]", 0, "2", "1, 2", "[1, 2]", "x: [1, 2]", "{x: [1, 2]}", "({x: [1, 2]})", "g({x: [1, 2]})", "(g({x: [1, 2]}))",
		"v := m[k](g({x: [1, 2]}))", text)
}

// A string with an escaped quote is one string; a bracket inside it does
// not pair with one outside.
func TestExpandEscapedQuote(t *testing.T) {
	text := `s := "a\"(b" + g(x)` + "\n"
	expandSteps(t, "a.go", text, "b\"", 0, "b", `a\"(b`, `"a\"(b"`, `s := "a\"(b" + g(x)`, text)
	expandSteps(t, "a.go", text, "x)", 0, "x", "(x)", `s := "a\"(b" + g(x)`, text)
}

// A bracket in a line comment does not count, unless the caret is in the
// comment.
func TestExpandCommentBracket(t *testing.T) {
	text := "x := g(1, // )\n\t2)\n"
	expandSteps(t, "a.go", text, "1,", 0, "1", "1, // )\n\t2", "(1, // )\n\t2)", "x := g(1, // )\n\t2)", text)
	expandSteps(t, "a.go", text, ")\n\t", 0, ")", "// )", "1, // )\n\t2", "(1, // )\n\t2)", "x := g(1, // )\n\t2)", text)
}

func TestExpandGoFuncBody(t *testing.T) {
	text := "package p\n\nfunc f() {\n\tif ok {\n\t\tg(1)\n\t\th(2)\n\t}\n\tz()\n}\n"
	body := "\n\tif ok {\n\t\tg(1)\n\t\th(2)\n\t}\n\tz()\n"
	expandSteps(t, "a.go", text, "g(1)", 0, "g", "g(1)", "\t\tg(1)\n\t\th(2)", "\n\t\tg(1)\n\t\th(2)\n\t", "{\n\t\tg(1)\n\t\th(2)\n\t}",
		"if ok {\n\t\tg(1)\n\t\th(2)\n\t}", "\tif ok {\n\t\tg(1)\n\t\th(2)\n\t}\n\tz()", body, "{"+body+"}", "func f() {"+body+"}",
		"package p\n\nfunc f() {"+body+"}", text)
}

func TestExpandYAMLAndMarkdown(t *testing.T) {
	y := "a:\n  b: 1\n  c:\n    d: 2\n    e: 3\nf: 4\n"
	expandSteps(t, "x.yaml", y, "2", 0, "2", "d: 2", "    d: 2\n    e: 3", "  c:\n    d: 2\n    e: 3", "  b: 1\n  c:\n    d: 2\n    e: 3",
		"a:\n  b: 1\n  c:\n    d: 2\n    e: 3", "a:\n  b: 1\n  c:\n    d: 2\n    e: 3\nf: 4", y)
	md := "# Title\n\nSome *text* (with a paren).\n\n- item\n"
	expandSteps(t, "x.md", md, "with", 1, "with", "with a paren", "(with a paren)", "Some *text* (with a paren).",
		"# Title\n\nSome *text* (with a paren).\n\n- item", md)
}

// CRLF: no end between CR and LF; tabs and non-ASCII words.
func TestExpandCRLFTabsNonASCII(t *testing.T) {
	text := "f(a)\r\ng(b)\r\n"
	expandSteps(t, "a.go", text, "a", 0, "a", "(a)", "f(a)", "f(a)\r\ng(b)", text)
	u := "\tx := \"héllo (wörld)\"\n"
	expandSteps(t, "a.go", u, "örld", 2, "wörld", "(wörld)", "héllo (wörld)", "\"héllo (wörld)\"", "x := \"héllo (wörld)\"", "\tx := \"héllo (wörld)\"", u)
}

// An edit, a move, or focus loss between expands ends the stack.
func TestExpandStackEnds(t *testing.T) {
	x := newHarness(t, "f(abc, d)\n")
	x.setSel(0, selection.Caret(3))
	x.do("select.expand")
	x.do("select.expand")
	x.wantSel("2>8")
	x.typ("Z")
	if x.doArgs("select.shrink", Args{}) != Failed {
		t.Fatalf("shrink after an edit: %s", x.sel())
	}
	x.setSel(0, selection.Caret(3))
	x.do("select.expand")
	x.do("cursor.charRight")
	x.do("select.charLeft")
	if x.doArgs("select.shrink", Args{}) != Failed {
		t.Fatal("shrink after a move")
	}
	x.setSel(0, selection.Caret(3))
	x.do("select.expand")
	x.ed.Event(x.host, port.FocusEvent{Focused: false})
	x.ed.Event(x.host, port.FocusEvent{Focused: true})
	if x.doArgs("select.shrink", Args{}) != Failed {
		t.Fatal("shrink after focus loss")
	}
	// an agent's edit (another writer) ends it too
	x.setSel(0, selection.Caret(3))
	x.do("select.expand")
	snap := x.doc.Buf.Snapshot()
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// \n"})
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if x.doArgs("select.shrink", Args{}) != Failed {
		t.Fatal("shrink after another writer's edit")
	}
	// expand is no edit: no undo step
	y := newHarness(t, "f(abc)\n")
	y.do("select.expand")
	y.do("select.expand")
	if y.doArgs("edit.undo", Args{}) == Done {
		t.Fatal("expand made an undo step")
	}
}

// Three cursors growing into one range merge; shrink gives back the three,
// with the main and the first as they were.
func TestExpandMultiCursorMerge(t *testing.T) {
	x := newHarness(t, "f(aa, bb, cc)\n")
	x.setSel(0, selection.Caret(3), selection.Caret(7), selection.Caret(11))
	x.ed.sync()
	s, _ := selection.NewFirst(2, 0, selection.Caret(3), selection.Caret(7), selection.Caret(11))
	x.ed.setSelFirst(s.MainIndex(), s.FirstIndex(), s.Ranges()...)
	x.do("select.expand")
	x.wantSel("2>4 6>8 10>12*")
	x.do("select.expand")
	x.wantSel("2>12")
	x.do("select.expand")
	x.wantSel("1>13")
	x.do("select.shrink")
	x.do("select.shrink")
	x.wantSel("2>4 6>8 10>12*")
	if f := x.ed.Selections().FirstIndex(); f != 0 {
		t.Fatalf("first %d after shrink, want 0", f)
	}
	x.do("select.shrink")
	x.wantSel("3 7 11*")
	x.do("select.collapse")
	x.wantSel("3") // esc keeps the first cursor
}

func TestSelectAllOccurrences(t *testing.T) {
	x := newHarness(t, "foo bar foo foobar foo\n")
	x.setSel(0, selection.Caret(9)) // in the second foo
	x.do("select.allOccurrences")
	x.wantSel("0>3 8>11* 19>22") // whole words: not foobar
	x.do("select.collapse")
	x.wantSel("8>11") // esc keeps the main one, which stays where it was
	x.do("select.collapse")
	x.wantSel("11")
	x.do("select.allOccurrences") // a caret at a word's end: that word
	x.wantSel("0>3 8>11* 19>22")
	x.do("select.addNextOccurrence") // add next still adds (its own rule: any foo, foobar's too)
	x.wantSel("0>3 8>11 12>15* 19>22")
	x.do("select.collapse")
	x.wantSel("8>11")
	x.typ("Q")

	// a selection: every occurrence of its text, not only whole words;
	// regex characters are plain
	y := newHarness(t, "a.b a.b axb a.bc\n")
	y.setSel(0, selection.Range{Anchor: 4, Head: 7})
	y.do("select.allOccurrences")
	y.wantSel("0>3 4>7* 12>15")
	z := newHarness(t, "héllo wörld héllo\n")
	z.setSel(0, selection.Caret(15))
	z.do("select.allOccurrences")
	z.wantSel("0>6 14>20*")
	// none: on a space; one: itself
	w := newHarness(t, "one  two\n")
	w.setSel(0, selection.Caret(4))
	if w.doArgs("select.allOccurrences", Args{}) != Failed {
		t.Fatal("selected on a space")
	}
	w.setSel(0, selection.Caret(6))
	w.do("select.allOccurrences")
	w.wantSel("5>8")
	// edits at all of them are one undo step
	x.setSel(0, selection.Caret(1))
	x.do("select.allOccurrences")
	x.typ("Y")
	x.wantText("Y bar Q foobar Y\n")
}

func TestSelectAllOccurrencesBig(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("10 MB")
	}
	var b strings.Builder
	for b.Len() < 10<<20 {
		if b.Len()%2000 < 20 {
			b.WriteString("needle ")
		}
		b.WriteString("haystack straw hay\n")
	}
	text := b.String()
	n := strings.Count(text, "needle")
	x := newHarness(t, text)
	x.setSel(0, selection.Caret(strings.Index(text, "needle")+2))
	best := time.Hour
	for range 3 {
		x.setSel(0, selection.Caret(strings.Index(text, "needle")+2))
		t0 := time.Now()
		x.do("select.allOccurrences")
		best = min(best, time.Since(t0))
	}
	if got := len(x.ed.Selections().Ranges()); got != n {
		t.Fatalf("%d selections, want %d", got, n)
	}
	t.Logf("%d occurrences in %d MB: %v", n, len(text)>>20, best)
	if best > loadbudget.Budget(50*time.Millisecond) {
		t.Fatalf("select all occurrences took %v", best)
	}
}

// In an excerpt only the lines it shows are searched: the word on hidden
// lines is not selected.
func TestSelectAllOccurrencesExcerpt(t *testing.T) {
	doc := NewDocument("word 1\nword 2\nword 3\nword 4\nword 5\nword 6\nword 7\nword 8\n", buffer.Options{})
	it, _ := excerptOf(t, 1, doc, offOfLine(doc, 4), offOfLine(doc, 5)) // line 4, one line of context: 3-5
	h := newListHarness(t, it)
	ed := h.l.EditorOf(1)
	ed.SelectRange(listHost{h.h}, offOfLine(doc, 4)+1, offOfLine(doc, 4)+1)
	if res, _ := ed.Exec(listHost{h.h}, "select.allOccurrences", Args{}); res != Done {
		t.Fatalf("select all: %v %q", res, ed.Message())
	}
	var got []string
	for _, r := range ed.Selections().Ranges() {
		got = append(got, fmt.Sprintf("%d:%d", r.From(), r.To()))
	}
	want := []string{fmt.Sprintf("%d:%d", offOfLine(doc, 3), offOfLine(doc, 3)+4), fmt.Sprintf("%d:%d", offOfLine(doc, 4), offOfLine(doc, 4)+4),
		fmt.Sprintf("%d:%d", offOfLine(doc, 5), offOfLine(doc, 5)+4)}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("selections %v, want %v (lines 3-5 only)", got, want)
	}
	// expand stays in the shown lines too
	ed.SelectRange(listHost{h.h}, offOfLine(doc, 4)+1, offOfLine(doc, 4)+1)
	for range 10 {
		ed.Exec(listHost{h.h}, "select.expand", Args{})
	}
	if r := ed.Selections().Main(); r.From() < offOfLine(doc, 3) || r.To() > offOfLine(doc, 6) {
		t.Fatalf("expand left the excerpt: %v", r)
	}
}

func TestMatchingBracket(t *testing.T) {
	x := newHarness(t, "a(b[c]d)e\n")
	for _, c := range []struct{ from, to int }{
		{1, 7}, // before ( : before its )
		{7, 1}, // before ) : before its (
		{2, 8}, // after ( : after its )
		{8, 2}, // after ) : after its (
		{4, 6}, // after [ : after ]
		{0, 0}, // nothing: stays
	} {
		x.setSel(0, selection.Caret(c.from))
		x.do("cursor.matchingBracket")
		x.wantSel(fmt.Sprint(c.to))
	}
	y := newHarness(t, "f(bb)\nx()\nf(a\n")
	y.setSel(0, selection.Caret(3)) // between the b's: the pair around, its closer
	y.do("cursor.matchingBracket")
	y.wantSel("4")
	y.setSel(0, selection.Caret(8)) // inside empty ()
	y.do("cursor.matchingBracket")
	y.wantSel("7")
	y.setSel(0, selection.Caret(13)) // unbalanced: stays, says so
	if y.doArgs("cursor.matchingBracket", Args{}) != Failed {
		t.Fatal("an unbalanced bracket matched")
	}
	y.wantSel("13")
	// a bracket inside a string does not pair with one outside
	z := newHarness(t, `f("(", x)`+"\n")
	z.doc.Path = "a.go"
	z.setSel(0, selection.Caret(2))
	z.do("cursor.matchingBracket")
	z.wantSel("9")
	// several cursors each move
	m := newHarness(t, "(a) [b] {c}\n")
	m.setSel(1, selection.Caret(0), selection.Caret(4), selection.Caret(8))
	m.do("cursor.matchingBracket")
	m.wantSel("2 6* 10")
}

// The partner off screen is shown by the jump rule (as Jump shows it); on
// screen, nothing scrolls.
func TestMatchingBracketJumpRule(t *testing.T) {
	text := "{\n" + strings.Repeat("\tx\n", 200) + "}\n"
	x := newHarness(t, text)
	x.do("cursor.matchingBracket")
	x.frame()
	x.wantSel(fmt.Sprint(len(text) - 2))
	y := newHarness(t, text)
	y.ed.Jump(y.host, len(text)-2, len(text)-2)
	y.frame()
	if x.ed.ScrollY() != y.ed.ScrollY() || x.ed.ScrollY() == 0 {
		t.Fatalf("scroll %v, Jump's %v", x.ed.ScrollY(), y.ed.ScrollY())
	}
	// back to the top: Jump's rule again
	x.do("cursor.matchingBracket")
	x.frame()
	if x.ed.ScrollY() != 0 {
		t.Fatalf("scroll %v after going back", x.ed.ScrollY())
	}
	// on screen: no scroll at all (the keys' margin would move a view
	// scrolled so the partner is at the edge)
	s := newHarness(t, strings.Repeat("\n", 30)+"(\n"+strings.Repeat("x\n", 10)+")\n"+strings.Repeat("\n", 30))
	s.ed.scrollBy(Units(25) * s.ed.rowU())
	s.frame()
	before := s.ed.ScrollY()
	s.setSel(0, selection.Caret(30))
	s.do("cursor.matchingBracket")
	s.frame()
	if s.ed.ScrollY() != before {
		t.Fatalf("scrolled from %v to %v for a partner on screen", before, s.ed.ScrollY())
	}
}

// The keys of each preset, key repeat, and keys before the next frame.
func TestSmartSelectKeys(t *testing.T) {
	type press struct {
		k port.Key
		r rune
		m port.Mods
	}
	cmd, sh, ctrl, alt := port.ModCmd, port.ModShift, port.ModCtrl, port.ModAlt
	for _, c := range []struct {
		name                  string
		src                   Source
		expand, shrink, all   press
		bracket, bracketShift press
	}{
		{"mac", MacKeymap, press{port.KeyRight, 0, ctrl | cmd | sh}, press{port.KeyLeft, 0, ctrl | cmd | sh}, press{port.KeyRune, 'L', cmd | sh},
			press{port.KeyRune, '\\', cmd | sh}, press{port.KeyRune, '|', cmd | sh}},
		{"vscode", VSCodeKeymap, press{port.KeyRight, 0, ctrl | cmd | sh}, press{port.KeyLeft, 0, ctrl | cmd | sh}, press{port.KeyRune, 'L', cmd | sh},
			press{port.KeyRune, '\\', cmd | sh}, press{port.KeyRune, '|', cmd | sh}},
		{"jetbrains", JetBrainsKeymap, press{port.KeyUp, 0, alt}, press{port.KeyDown, 0, alt}, press{port.KeyRune, 'g', ctrl | cmd},
			press{port.KeyRune, 'm', ctrl}, press{port.KeyRune, 'M', ctrl}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, err := NewKeymapLayer(c.src)
			if err != nil {
				t.Fatal(err)
			}
			x := newHarness(t, "f(aa, (bb), aa)\n")
			x.ed.Input = l
			k := func(p press) { x.ed.Event(x.host, port.KeyEvent{Key: p.k, Rune: p.r, Mods: p.m}) }
			x.setSel(0, selection.Caret(8))
			for range 3 { // key repeat, no frame between
				k(c.expand)
			}
			x.wantSel("2>14")
			k(c.shrink)
			k(c.shrink)
			x.wantSel("7>9")
			x.frame()
			x.setSel(0, selection.Caret(2))
			k(c.all)
			x.wantSel("2>4* 12>14")
			x.setSel(0, selection.Caret(1))
			k(c.bracket)
			x.wantSel("14")
			k(c.bracketShift)
			x.wantSel("1")
			// the other preset's keys do nothing here
			if c.name == "jetbrains" {
				k(press{port.KeyRune, 'L', cmd | sh})
				x.wantSel("1")
			}
		})
	}
}

// While a composition is open the keys are the input method's: expand does
// nothing to it.
func TestExpandLeavesComposition(t *testing.T) {
	l, _ := NewKeymapLayer(MacKeymap)
	x := newHarness(t, "f(ab)\n")
	x.ed.Input = l
	x.setSel(0, selection.Caret(3))
	x.ed.SetMarkedRange(2, 4)
	if s, e, ok := x.ed.MarkedRange(); !ok || s != 2 || e != 4 {
		t.Skip("no composition in this harness")
	}
	x.ed.Event(x.host, port.KeyEvent{Key: port.KeyRight, Mods: port.ModCtrl | port.ModCmd | port.ModShift})
	if s, e, ok := x.ed.MarkedRange(); !ok || s != 2 || e != 4 {
		t.Fatalf("composition %d..%d %v after the expand key", s, e, ok)
	}
	x.wantText("f(ab)\n")
}

// Random text of brackets, quotes, comments, blanks and words, balanced or
// not: every expand strictly grows and stays on caret stops, the last one
// is the whole text, shrink walks back exactly; a bracket jump and the jump
// back return to the start.
func TestSmartSelectRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	parts := []string{"(", ")", "[", "]", "{", "}", "\"", "'", "`", "\\", "//", " ", "\t", "\n", "\r\n", "ab", "é", "x", "#", "  "}
	for it := range 400 {
		var b strings.Builder
		for range rng.IntN(40) {
			b.WriteString(parts[rng.IntN(len(parts))])
		}
		text := b.String()
		x := newHarness(t, text)
		x.doc.Path = []string{"a.go", "a.yaml", "a.md", ""}[it%4]
		x.ed.sync()
		at := x.ed.snapOff(rng.IntN(len(text)+1), false)
		x.setSel(0, selection.Caret(at))
		var seen []selection.Range
		prev := x.ed.Selections().Main()
		for x.doArgs("select.expand", Args{}) == Done {
			r := x.ed.Selections().Main()
			if r.From() > prev.From() || r.To() < prev.To() || r == prev || x.ed.snapOff(r.From(), false) != r.From() || x.ed.snapOff(r.To(), false) != r.To() {
				t.Fatalf("%q at %d: expand from %v to %v", text, at, prev, r)
			}
			seen = append(seen, prev)
			prev = r
			if len(seen) > 100 {
				t.Fatalf("%q: no end to expanding", text)
			}
		}
		if prev.From() != 0 || prev.To() != len(text) {
			t.Fatalf("%q at %d: expanding stopped at %v", text, at, prev)
		}
		for i := len(seen) - 1; i >= 0; i-- {
			x.do("select.shrink")
			if r := x.ed.Selections().Main(); r.From() != seen[i].From() || r.To() != seen[i].To() {
				t.Fatalf("%q: shrink to %v, want %v", text, r, seen[i])
			}
		}
		x.setSel(0, selection.Caret(at))
		if x.doArgs("cursor.matchingBracket", Args{}) == Done {
			to := x.ed.Selections().Main().Head
			sc := x.ed.newBrScan()
			if x.ed.snapOff(to, false) != to {
				t.Fatalf("%q: jumped inside a cluster at %d", text, to)
			}
			// from a paired bracket after the caret, the jump back returns
			_, paired := sc.partner(at)
			if _, in := sc.regionAround(at, at); !in && sc.isBr(at) && paired {
				x.do("cursor.matchingBracket")
				if got := x.ed.Selections().Main().Head; got != at {
					t.Fatalf("%q: %d -> %d -> %d", text, at, to, got)
				}
			}
		}
	}
}

// In 10 MB of short lines each expand reads only as far as its step can
// reach (a press stays well under a frame); a bracket with no partner
// reads at most maxScan each way.
func TestExpandBigFile(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("10 MB")
	}
	text := strings.Repeat("x := f(a, b)\n", 800_000)
	x := newHarness(t, text)
	x.doc.Path = "a.go"
	x.setSel(0, selection.Caret(len(text)/2+7))
	var worst time.Duration
	steps := 0
	for {
		t0 := time.Now()
		res := x.doArgs("select.expand", Args{})
		worst = max(worst, time.Since(t0))
		if res != Done {
			break
		}
		steps++
	}
	if r := x.ed.Selections().Main(); steps != 5 || r.From() != 0 || r.To() != len(text) {
		t.Fatalf("%d steps to %v", steps, r)
	}
	y := newHarness(t, "{"+text)
	y.setSel(0, selection.Caret(len(text)/2))
	t0 := time.Now()
	y.do("cursor.matchingBracket")
	worst = max(worst, time.Since(t0))
	t.Logf("slowest press: %v", worst)
	if worst > loadbudget.Budget(100*time.Millisecond) {
		t.Fatalf("a press took %v", worst)
	}
}

// quickStop never says a place is a stop when the full rule says not
// (every place of random text of joiners, marks, flags, CR LF, Hangul,
// emoji and plain letters).
func TestQuickStopAgreesWithSnap(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 5))
	runes := []string{"a", "\r", "\n", "‍", "́", "ः", "्", "क", "ष", "🇯", "🇵", "👍", "🏽", "👨", "️", "ᄀ", "ᅡ", "ᆨ", "가", "؀", "1", "日", "é"}
	for range 3000 {
		var b strings.Builder
		for range rng.IntN(12) + 1 {
			b.WriteString(runes[rng.IntN(len(runes))])
		}
		x := newHarness(t, b.String())
		x.ed.sync()
		for off := 0; off <= x.ed.text.Len(); off++ {
			if !quickStop(x.ed.text, off) {
				continue
			}
			p := x.ed.text.OffsetToPoint(off)
			ls := off - p.Col
			n := x.ed.text.LineEnd(p.Line) - ls
			if p.Col > n || ls+x.ed.lt().snap(p.Line, p.Col, false) != off {
				t.Fatalf("%q at %d: quickStop says a stop, snap does not", b.String(), off)
			}
		}
	}
}

// A long line's lexer marks (kept across presses, per revision) change no
// answer: expand steps at random places of long random lines, with the marks
// of earlier presses and of an edit before, equal those found with none.
func TestLineMarksChangeNothing(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 2))
	parts := []string{"(", ")", "[", "]", "{", "}", "\"", "'", "`", "\\", "ab", " ", "é", "x", "//"}
	for range 6 {
		var b strings.Builder
		for b.Len() < 3*markEvery {
			b.WriteString(parts[rng.IntN(len(parts))])
		}
		text := b.String() + "\n"
		x := newHarness(t, text)
		x.doc.Path = []string{"a.go", "a.json"}[rng.IntN(2)]
		x.ed.sync()
		for range 40 {
			if rng.IntN(8) == 0 { // an edit: the marks of the revision before must go
				x.setSel(0, selection.Caret(x.ed.snapOff(rng.IntN(x.ed.text.Len()), false)))
				x.typ(parts[rng.IntN(len(parts))])
				x.ed.sync()
			}
			at := x.ed.snapOff(rng.IntN(x.ed.text.Len()), false)
			r := selection.Range{Anchor: at, Head: at}
			for range 4 {
				got, ok1 := x.ed.expandOne(x.ed.newBrScan(), r.From(), r.To())
				x.ed.lexMarks = nil
				want, ok2 := x.ed.expandOne(x.ed.newBrScan(), r.From(), r.To())
				if got != want || ok1 != ok2 {
					t.Fatalf("at %v: with marks %v, without %v", r, got, want)
				}
				if !ok1 {
					break
				}
				r = got
			}
		}
	}
}

// pairStream (one pass, nothing recorded) gives pairAround's answers.
func TestPairStreamAgrees(t *testing.T) {
	rng := rand.New(rand.NewPCG(4, 8))
	parts := []string{"(", ")", "[", "]", "{", "}", "\"", "'", "\\", "ab", " ", "\n", "é", "//"}
	for range 3000 {
		var b strings.Builder
		for range rng.IntN(60) {
			b.WriteString(parts[rng.IntN(len(parts))])
		}
		x := newHarness(t, b.String())
		x.doc.Path = "a.go"
		x.ed.sync()
		n := x.ed.text.Len()
		for range 10 {
			f := rng.IntN(n + 1)
			t2 := min(n, f+rng.IntN(8))
			sc := x.ed.newBrScan()
			lo, hi := rng.IntN(f+1), t2+rng.IntN(n-t2+1)
			sc = sc.narrow(f, t2, n)
			sc.lo, sc.hi = max(sc.lo, lo), min(sc.hi, hi)
			a1, b1, ok1 := sc.pairStream(f, t2)
			sc.lexed = nil
			a2, b2, ok2 := sc.pairAround(f, t2)
			if a1 != a2 || b1 != b2 || ok1 != ok2 {
				t.Fatalf("%q [%d,%d) in [%d,%d): stream %d %d %v, around %d %d %v", b.String(), f, t2, sc.lo, sc.hi, a1, b1, ok1, a2, b2, ok2)
			}
		}
	}
}
