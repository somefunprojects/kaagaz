package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// agentRewrites replaces the whole text of x's document as another writer.
func agentRewrites(t *testing.T, x *harness, text string) {
	t.Helper()
	snap := x.doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: snap.Text().Len(), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	x.frame()
}

// enterAtEnd presses enter at the end of the text and returns the new line.
func enterAtEnd(x *harness) string {
	x.setSel(0, selection.Caret(len(x.text())))
	x.do("edit.newline")
	return x.text()[strings.LastIndex(x.text(), "\n")+1:]
}

const (
	twoSpaces  = "f {\n  a {\n    b\n  }\n}\ng {"
	fourSpaces = "f {\n    a {\n        b\n    }\n}\ng {"
)

func TestUnitFollowsTheText(t *testing.T) {
	// another writer rewrites the file with another unit: the next enter
	// uses the text's unit, not the one seen at open
	x := newHarness(t, fourSpaces)
	if got := enterAtEnd(x); got != "    " {
		t.Fatalf("four-space file: new line %q", got)
	}
	agentRewrites(t, x, twoSpaces)
	if got := enterAtEnd(x); got != "  " {
		t.Fatalf("after a rewrite to two spaces: new line %q", got)
	}
	agentRewrites(t, x, strings.ReplaceAll(twoSpaces, "  ", "\t"))
	if got := enterAtEnd(x); got != "\t" {
		t.Fatalf("after a rewrite to tabs: new line %q", got)
	}

	// the person's own edit that changes the unit: select all, type
	x.setSel(0, selection.Range{Anchor: 0, Head: len(x.text())})
	x.typ(twoSpaces)
	if got := enterAtEnd(x); got != "  " {
		t.Fatalf("after typing a two-space text: new line %q", got)
	}
}

func TestUnitOfAnEmptyFileThenTyped(t *testing.T) {
	x := newHarnessDoc(t, func(o buffer.Options) *Document { d := NewDocument("", o); d.Path = "a.ts"; return d })
	x.typ("f {")
	if got := enterAtEnd(x); got != "    " { // no indentation yet: a .ts gets four
		t.Fatalf("empty .ts: new line %q", got)
	}
	x.setSel(0, selection.Range{Anchor: 0, Head: len(x.text())})
	x.typ("f {\n  a\n}\ng {")
	if got := enterAtEnd(x); got != "  " { // the person's two spaces now decide
		t.Fatalf("after typing two-space indentation: new line %q", got)
	}
}

func TestUnitIsTheSameInEveryView(t *testing.T) {
	// a pane and an excerpt (another editor) of one document agree, before
	// and after another writer changes the unit
	x := newHarness(t, fourSpaces)
	y := &harness{t: t, host: &nopHost{}, now: x.now, doc: x.doc}
	y.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	y.frame()
	if a, b := x.ed.unit(), y.ed.unit(); a != "    " || b != a {
		t.Fatalf("units %q and %q", a, b)
	}
	agentRewrites(t, x, twoSpaces)
	y.frame()
	if a, b := x.ed.unit(), y.ed.unit(); a != "  " || b != a {
		t.Fatalf("after a rewrite: units %q and %q", a, b)
	}
	if got := enterAtEnd(y); got != "  " {
		t.Fatalf("the second view's enter: new line %q", got)
	}
}

func TestTabUsesTheCommonStep(t *testing.T) {
	// four spaces throughout, one continuation line aligned by two: the
	// tab key types four (the smallest run, used before, gave two)
	src := "x = a\n  .b()\nclass A {\n    f() {\n        return\n    }\n}\n"
	x := newHarness(t, src+"z")
	x.setSel(0, selection.Caret(len(src)))
	x.do("edit.tab")
	x.wantText(src + "    z")
	x.setSel(0, selection.Range{Anchor: 0, Head: len(x.text())})
	x.do("edit.outdent") // and outdent takes up to four
	if !strings.Contains(x.text(), "\nz") || !strings.Contains(x.text(), "\nclass A {\nf() {\n    return\n}") {
		t.Fatalf("outdent: %q", x.text())
	}
}

func TestDetectIndentSteps(t *testing.T) {
	for _, c := range []struct{ text, name, want string }{
		{"a\n  b\n    c\n  d\ne", "x.py", "  "},
		{"a\n    b\n        c\n    d\ne", "x.py", "    "},
		{"a\n  .b\nc {\n    d {\n        e\n    }\n}", "x.js", "    "}, // common step, not smallest
		{"a\n\tb\n\t\tc\n  d", "x.js", "\t"},                           // more tabs
		{"/*\n * a\n * b\n */\nx", "x.c", "    "},                      // one-space comment stars say nothing
		{"a\n   b\n      c\n   d", "x.py", "   "},                      // three
		{"a\n  b\n    c\n      d\n    e\n  f\ng\n    h", "x.py", "  "}, // dedents of two and four: two wins
		{"", "Makefile", "\t"},
		{"", "x.rs", "    "},
		{"a\n  \n\n b", "x.rs", "    "}, // blank and one-space lines only: the default
	} {
		if got := detectIndent([]string{c.text}, c.name); got != c.want {
			t.Errorf("%q (%s): %q, want %q", c.text, c.name, got, c.want)
		}
	}
}

func TestUnitCostPerEnter(t *testing.T) {
	loadbudget.Watch(t)
	// a press never pays for the size of the file: the unit's work after
	// each enter (a new revision) in 100k-line files, flat and indented,
	// stays under a millisecond (the median of 21, for a loaded machine)
	for _, c := range []struct{ name, line string }{
		{"flat", "The quick brown fox jumps over the lazy dog, and some more words.\n"},
		{"code", "    if x {\n        return f(a, b)\n    }\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := strings.Repeat(c.line, 100000/strings.Count(c.line, "\n")) + "f("
			x := newHarnessDoc(t, func(o buffer.Options) *Document { d := NewDocument(src, o); d.Path = "a.txt"; return d })
			x.setSel(0, selection.Caret(len(src)))
			var ds []time.Duration
			for range 21 {
				x.do("edit.newline")
				x.typ("(")
				t0 := time.Now()
				x.ed.unit()
				ds = append(ds, time.Since(t0))
			}
			slices.Sort(ds)
			t.Logf("%s: median %v, worst %v", c.name, ds[10], ds[20])
			if ds[10] > loadbudget.Budget(time.Millisecond) {
				t.Fatalf("the unit's work per enter: median %v in a 100k-line %s file", ds[10], c.name)
			}
		})
	}
}

func TestUnitSampleSpreadThroughTheFile(t *testing.T) {
	doc := "\"\"\"\n" + strings.Repeat("Example:\n        >>> f(1)\n", 1500) + "\"\"\"\n" // ~40 KB stepping by 8
	code := strings.Repeat("def m(self):\n    if x:\n        return x\n    return self\n\n", 4000)
	for _, c := range []struct{ name, src, path, want string }{
		{"docstring then code", doc + code, "a.py", "    "},
		{"one line longer than a window", "f {\n" + strings.Repeat("a", 300<<10) + "\n  b {\n    c\n  }\n}\n" + strings.Repeat("  x\ny\n", 30000), "a.js", "  "},
		{"crlf", strings.Repeat("f {\r\n  a\r\n  \r\n}\r\n", 30000), "a.js", "  "},
		{"crlf small", "f {\r\n  a\r\n}\r\n", "a.js", "  "},
	} {
		x := newHarnessDoc(t, func(o buffer.Options) *Document { d := NewDocument(c.src, o); d.Path = c.path; return d })
		if got := x.ed.unit(); got != c.want {
			t.Errorf("%s: unit %q, want %q", c.name, got, c.want)
		}
	}
}
