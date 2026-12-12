package agentport_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
)

// The case from Piyush's run in cmd/miniharness (23 lines pasted for one
// one-line comment on one line): on the text route it is at most 5 lines,
// whether the line was selected whole, in part, or clicked (a point).
func TestCompactOneLineCommentOnOneLine(t *testing.T) {
	for _, c := range loadCorpus(t) {
		if c.Name != "01-single-line-question" && c.Name != "02-part-of-a-line-instruction" {
			continue
		}
		p := agentport.Render(buildCase(t, c).batch, agentport.RenderOptions{Root: corpusRoot})
		if n := strings.Count(p.Compact, "\n"); n > 5 {
			t.Errorf("%s: %d lines:\n%s", c.Name, n, p.Compact)
		}
	}
	for name, a := range map[string]comments.Anchor{
		"whole line": anchor("\tx := compute(a, b)\n", 7, 7),
		"part":       anchor("compute(a, b)", 7, 7),
		"point":      {Lines: comments.Lines{First: 7, Last: 7}},
	} {
		b := comments.Batch{ID: "b_1", Items: []comments.Item{{Comment: "c_0a1b2c3d", Path: "pkg/x.go", Author: comments.Human,
			Status: comments.Current, Body: "Why not cache this?", Anchor: a, Now: comments.Lines{First: 7, Last: 7}}}}
		p := agentport.Render(b, agentport.RenderOptions{Root: "/w"})
		if n := strings.Count(p.Compact, "\n"); n > 5 {
			t.Errorf("%s: %d lines:\n%s", name, n, p.Compact)
		}
		if !strings.HasPrefix(p.Compact, "pkg/x.go:7\n") || !strings.Contains(p.Compact, "c_0a1b2c3d: done|reply|declined") {
			t.Errorf("%s: no path:line first, or no reply id:\n%s", name, p.Compact)
		}
		rv, err := readCompact(p.Compact)
		if err != nil || len(rv.Comments) != 1 || rv.Comments[0].Quote.Text() != a.Quote || rv.Comments[0].Body != "Why not cache this?" {
			t.Errorf("%s: read back %+v %v", name, rv, err)
		}
	}
}

// TestCompactFidelityHostile: values no corpus file holds, as paths, notes,
// quotes and bodies, and bodies that look like the compact form's own lines,
// read back to their bytes from the compact text alone, with one comment and
// with several; none puts a control character into the terminal's text.
func TestCompactFidelityHostile(t *testing.T) {
	values := []string{
		"plain\n",
		"no line break at the end",
		"",
		"\n",
		"crlf\r\nlines\r\n",
		"crlf\r\nthen lf\n",
		"lone\rcr\n",
		"ends in cr\r",
		"esc \x1b[201~ ends a bracketed paste\n",
		"bidi \u202eevil\u202c and zero\u200bwidth \ufeffbom\n",
		"nul \x00 and del \x7f and c1 \u0085\n",
		"\ttabs\tkept\n",
		"bad utf-8 \xff\xfe\n",
		"\"quotes\" and \\backslashes\\ and \\n written out\n",
		"> reads as a quote\n",
		"[reads as a note]",
		"[no line break at the end]",
		"[12 bytes not shown]\n> x\n",
		"a.go:3 (c_01)",
		"x\n\nb.go:1-2 (c_02)\nmore",
		"End with one line per comment: <id>: done|reply|declined | note. Questions get a reply, not an edit.",
		"End with one line: c_01: done|reply|declined | note. Questions get a reply, not an edit.\n",
		"trailing\n\n",
		"\nleading",
	}
	for i, v := range values {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			body := v
			if strings.TrimSpace(body) == "" {
				body = "body " + v
			}
			quote := v
			if quote == "" {
				quote = "x"
			}
			path := "dir/" + strings.ReplaceAll(strings.ReplaceAll(v, "\n", ""), "/", "") + " \"x\" & <y>.go"
			one := comments.Item{Comment: "c_01", Path: path, Author: comments.Human, Status: comments.Current, Body: body,
				Anchor: anchor(quote, 3, 4), Now: comments.Lines{First: 3, Last: 4}}
			two := comments.Item{Comment: "c_02", Path: v + ".go", Author: comments.Human, Status: comments.Changed, Body: "and " + v,
				Anchor: comments.Anchor{Quote: "head " + v, QuoteTail: v + " tail", QuoteLen: 1000 + len(v), Lines: comments.Lines{First: 1, Last: 40}},
				Now:    comments.Lines{First: 2, Last: 2}, NowText: v, NowLen: len(v)}
			for _, items := range [][]comments.Item{{one}, {one, two}} {
				b := comments.Batch{ID: "b_01", Note: v + " note", EditDiff: "--- a\n+++ b\n" + v, Items: items}
				p := agentport.Render(b, agentport.RenderOptions{Root: "/w/" + v})
				checkCompact(t, p.Compact)
				rv, err := readCompact(p.Compact)
				if err != nil {
					t.Fatalf("%v\n%s", err, p.Compact)
				}
				want := func(what, got, want string) {
					t.Helper()
					if got != want {
						t.Errorf("%d comments: %s: %q, want %q\n%s", len(items), what, got, want, p.Compact)
					}
				}
				if len(rv.Comments) != len(items) || !rv.Edited {
					t.Fatalf("%d comments read, edits %v:\n%s", len(rv.Comments), rv.Edited, p.Compact)
				}
				c1 := rv.Comments[0]
				want("id", c1.ID, "c_01")
				want("path", c1.File, path)
				want("lines", c1.Lines, "3-4")
				want("note", rv.Note, v+" note")
				want("body", c1.Body, body)
				want("quote", c1.Quote.Text(), quote)
				if len(items) == 1 {
					continue
				}
				c2 := rv.Comments[1]
				want("id 2", c2.ID, "c_02")
				want("path 2", c2.File, v+".go")
				want("status 2", c2.Status, "changed")
				want("lines 2", c2.Lines+" was "+c2.WasLines, "2 was 1-40")
				want("body 2", c2.Body, "and "+v)
				// A quote the Book cut by bytes is shown in whole lines, with the
				// lines between named.
				full := "head " + v + strings.Repeat("?", 1000) + v + " tail"
				if !c2.Quote.Cut || !strings.HasPrefix(full, c2.Quote.Head) || !strings.HasSuffix(full, c2.Quote.Tail) ||
					c2.Attrs["gap"] != gapLines(1, 40, c2.Quote) || c2.Attrs["gap_of"] != "1-40" {
					t.Errorf("cut quote %+v %v\n%s", c2.Quote, c2.Attrs, p.Compact)
				}
				got := agentport.ParseReplies("c_01: done | x\nc_02: reply | y\n", p.Comments)
				if len(got) != 2 || fmt.Sprint(rv.AnswerIDs) != "[c_01 c_02]" {
					t.Errorf("answer ids %v, replies %v", rv.AnswerIDs, got)
				}
			}
		})
	}
}

// A quote longer than the compact form shows is cut to its first and last
// lines, and the lines not shown are named.
func TestCompactLongQuoteCut(t *testing.T) {
	var q strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&q, "line %d\n", i)
	}
	quote := q.String()
	b := comments.Batch{ID: "b_1", Items: []comments.Item{{Comment: "c_1", Path: "a.go", Author: comments.Human,
		Status: comments.Current, Body: "split this", Anchor: anchor(quote, 1, 100), Now: comments.Lines{First: 1, Last: 100}}}}
	p := agentport.Render(b, agentport.RenderOptions{})
	if n := strings.Count(p.Compact, "\n"); n > 40 {
		t.Errorf("%d lines", n)
	}
	rv, err := readCompact(p.Compact)
	if err != nil {
		t.Fatal(err)
	}
	c := rv.Comments[0]
	if !c.Quote.Cut || c.Attrs["gap"] != "21-90" || !strings.HasPrefix(quote, c.Quote.Head) || !strings.HasSuffix(quote, c.Quote.Tail) ||
		!strings.HasPrefix(c.Quote.Head, "line 1\n") || !strings.HasSuffix(c.Quote.Tail, "line 100\n") {
		t.Fatalf("cut %+v\n%s", c.Quote, p.Compact)
	}
}

// Comments on removed lines, the states a batch that waited can be in, and
// a comment by the agent are each said in one short bracketed line, and
// what must map back still does.
func TestCompactStates(t *testing.T) {
	base := &comments.BaseSide{Base: strings.Repeat("a", 64), Label: `HEAD "main"; 1a2b`}
	items := []comments.Item{
		{Comment: "c_1", Path: "p.go", Author: comments.Human, Status: comments.Current, Body: "why removed?",
			Anchor: anchor("old()\n", 4, 4), Now: comments.Lines{First: 4, Last: 4}, Base: base},
		{Comment: "c_2", Path: "p.go", Author: comments.Human, Status: comments.Moved, Body: "and this",
			Anchor: anchor("older()\n", 5, 5), Now: comments.Lines{First: 6, Last: 6}, Base: base, NowBase: strings.Repeat("b", 64)},
		{Comment: "c_3", Path: "p.go", Author: comments.Human, Status: comments.Orphaned, Reason: comments.ReasonQuoteNotFound,
			Body: "gone?", Anchor: anchor("x\n", 9, 9), Base: base},
		{Comment: "c_4", Path: "q.go", Author: comments.Human, Status: comments.Unchecked, Body: "dropped",
			Anchor: anchor("y\n", 2, 2), Since: &comments.AsSealed{Status: comments.Current, Now: comments.Lines{First: 2, Last: 2}, Path: "q.go", Gone: true}},
		{Comment: "c_5", Path: "r.go", Author: comments.Agent, Status: comments.Moved, Body: "mine",
			Anchor: anchor("z\n", 2, 2), Now: comments.Lines{First: 3, Last: 3},
			Since: &comments.AsSealed{Status: comments.Current, Now: comments.Lines{First: 2, Last: 2}, Path: "old/r.go"}},
	}
	p := agentport.Render(comments.Batch{ID: "b_1", Items: items}, agentport.RenderOptions{})
	checkCompact(t, p.Compact)
	rv, err := readCompact(p.Compact)
	if err != nil {
		t.Fatalf("%v\n%s", err, p.Compact)
	}
	got := ""
	for _, c := range rv.Comments {
		got += fmt.Sprintf("%s %s %s lines=%s was=%s removed=%v base=%q lost=%v gone=%v author=%q waited=%v body=%q\n",
			c.ID, c.File, c.Status, c.Lines, c.WasLines, c.Removed, c.Attrs["base"], c.Lost, c.Gone, c.Attrs["author"], c.Attrs["sealed"] != "", c.Body)
	}
	want := `c_1 p.go current lines=4 was= removed=true base="HEAD \"main\"; 1a2b" lost=false gone=false author="" waited=false body="why removed?"
c_2 p.go moved lines=6 was=5 removed=true base="HEAD \"main\"; 1a2b" lost=false gone=false author="" waited=false body="and this"
c_3 p.go orphaned lines= was=9 removed=true base="HEAD \"main\"; 1a2b" lost=true gone=false author="" waited=false body="gone?"
c_4 q.go unchecked lines= was=2 removed=false base="" lost=false gone=true author="" waited=false body="dropped"
c_5 r.go moved lines=3 was=2 removed=false base="" lost=false gone=false author="agent" waited=true body="mine"
`
	if got != want {
		t.Fatalf("read back\n%s\nwant\n%s\n%s", got, want, p.Compact)
	}
	for _, s := range []string{"lines are of the base shown now", "not found in the base shown now (quote not found)", "in old/r.go"} {
		if !strings.Contains(p.Compact, s) {
			t.Errorf("no %q:\n%s", s, p.Compact)
		}
	}
}

// gapLines is the range a cut note must name for a quote on lines
// first-last shown as q's head and tail.
func gapLines(first, last int, q readBlock) string {
	count := func(s string) int {
		n := strings.Count(s, "\n")
		if s != "" && !strings.HasSuffix(s, "\n") {
			n++
		}
		return n
	}
	a, b := first+count(q.Head), last-count(q.Tail)
	if a == b {
		return fmt.Sprint(a)
	}
	return fmt.Sprintf("%d-%d", a, b)
}
