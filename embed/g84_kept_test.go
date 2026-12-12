package embed

// The evidence's review-pane cases that R84 makes work, without the ruled
// copies: TestEv12ReachReviewCode and TestEv12ReachReviewRemoved, case for
// case, with the same helpers and assertions, minus g84Copies. Those are
// refused instead, and said: g84_refusal_test.go.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// g84Copies are the cases R84 refuses (ruled): the review shows their change
// as a read-only copy of its own text, never the file, so a comment there
// has no file's place. "No comment, this is a copy: open its file or tell
// the agent" (TestG84RefuseReviewCodeCopy, TestG84RefuseReviewRemovedCopy).
var g84Copies = map[ev12Surface][]string{
	ev12Review:  {"CRLF line", "CRLF range", "trailing tab", "look-alike letters", "last line without a final newline changed"},
	ev12Removed: {"trailing tab", "no final newline", "CRLF"},
}

func g84Kept(s ev12Surface, name string) bool {
	for _, n := range g84Copies[s] {
		if n == name {
			return false
		}
	}
	return true
}

// TestEv12ReachReviewCode's cases (ev12RunSurface on the review) but the copies.
func TestG84ReachReviewCodeKept(t *testing.T) {
	s := ev12Review
	for _, c := range ev12Cases() {
		plus := c.g == ev12Plus || c.g == ev12PlusDrag || c.g == ev12PlusOnSel
		if plus || !g84Kept(s, c.name) {
			continue // the review pane has no +; a copy is refused
		}
		t.Run(c.name, func(t *testing.T) {
			root, head := c.repo(t)
			w := c.w
			if w == 0 {
				w = 900
			}
			p := ev12New(t, root, head, "", ev12Size(w, 700))
			p.into(s, c.path)
			switch c.name {
			case "range", "range backwards", "320 px range":
				// Expand line 3's excerpt downward via Show-more so lines 3-5 are in one live excerpt.
				a, _ := p.seeLine(3, "same new")
				p.press(port.Point{X: a.X + 10, Y: a.Y}, 1, 0)
				p.sf.key(port.KeyDown, port.ModCtrl|port.ModAlt)
				p.frame()
			case "no final newline":
				// Expand line 5's excerpt downward via Show-more so line 7 (whose own item is a
				// read-only copy because it lost its final newline) shows in line 5's live excerpt.
				a, _ := p.seeLine(5, "same new")
				p.press(port.Point{X: a.X + 10, Y: a.Y}, 1, 0)
				p.sf.key(port.KeyDown, port.ModCtrl|port.ModAlt)
				p.frame()
			}
			p.gesture(s, c)
			body := c.body
			if body == "" {
				body = "please look at this"
			}
			p.say(body)
			p.send()
			quote := c.quote
			if c.g == ev12TripleKey {
				quote = strings.TrimSuffix(quote, "\n")
			}
			p.wantOne(ev12Want{path: c.path, first: c.first, last: c.last, quote: quote, body: body})
		})
	}
}

// TestEv12ReachReviewRemoved's cases but the copies.
func TestG84ReachReviewRemovedKept(t *testing.T) {
	for _, c := range []ev12Case{
		{name: "one line", a: "omega old", first: 7, quote: "omega old\n"},
		{name: "first line", a: "alpha old", first: 1, quote: "alpha old\n"},
		{name: "last line", a: "omega old", first: 7, quote: "omega old\n"},
		{name: "middle line", a: "same old again", first: 5, quote: "same old again\n"},
		{name: "320 px", w: 320, a: "omega old", first: 7, quote: "omega old\n"},
		{name: "path with spaces", path: "dir with spaces/my file.go", a: "omega old", first: 7, quote: "omega old\n"},
		{name: "non-ASCII path", path: "été/日本.go", a: "omega old", first: 7, quote: "omega old\n"},
		{name: "twice, the first", base: "top\ntwin\nk1\nk2\nk3\ntwin\nend\n", now: "top\nA\nk1\nk2\nk3\nB\nend\n", a: "twin", first: 2, quote: "twin\n"},
		{name: "twice, the second", base: "top\ntwin\nk1\nk2\nk3\ntwin\nend\n", now: "top\nA\nk1\nk2\nk3\nB\nend\n", a: "twin", an: 1, first: 6, quote: "twin\n"},
		{name: "a twin that is still there", base: "twin\nk1\ntwin\nend\n", now: "twin\nk1\nX\nend\n", a: "twin", first: 3, quote: "twin\n"},
		{name: "only removed, first", base: "bye first\nk1\nk2\n", now: "k1\nk2\n", a: "bye first", first: 1, quote: "bye first\n"},
		{name: "only removed, middle", base: "k1\nbye middle\nk2\n", now: "k1\nk2\n", a: "bye middle", first: 2, quote: "bye middle\n"},
		{name: "only removed, last", base: "k1\nk2\nbye last\n", now: "k1\nk2\n", a: "bye last", first: 3, quote: "bye last\n"},
		{name: "second row of a run", base: "k1\ngone A\ngone B\ngone C\nk2\n", now: "k1\nk2\n", a: "gone B", first: 3, quote: "gone B\n"},
		{name: "non-ASCII", base: "k1\ncafé 日本\nk2\n", now: "k1\nX\nk2\n", a: "日本", first: 2, quote: "café 日本\n"},
		{name: "tabs", base: "k1\n\told()\nk2\n", now: "k1\nX\nk2\n", a: "old()", first: 2, quote: "\told()\n"},
		{name: "trailing tab", base: "k1\nolden\t\nk2\n", now: "k1\nX\nk2\n", a: "olden", first: 2, quote: "olden\t\n"},
		{name: "no final newline", base: "k1\nk2\nolden", now: "k1\nk2\nX\n", a: "olden", first: 3, quote: "olden"},
		{name: "Go declaration", base: "package p\n\nfunc A() int {\n\treturn 1\n}\n", now: "package p\n\nfunc A() int {\n\treturn 2\n}\n", a: "return 1", first: 4, quote: "\treturn 1\n"},
		{name: "Go declaration removed whole", base: "package p\n\nfunc A() {}\n\nfunc Bye() {}\n", now: "package p\n\nfunc A() {}\n", a: "func Bye", first: 5, quote: "func Bye() {}\n"},
		{name: "CRLF", base: "k1\r\nolden\r\nk2\r\n", now: "k1\r\nX\r\nk2\r\n", a: "olden", first: 2, quote: "olden\r\n"},
	} {
		if !g84Kept(ev12Removed, c.name) {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			if c.path == "" {
				c.path = "edit.go"
			}
			if c.base == "" {
				c.base, c.now = ev12Base, ev12Now
			}
			if c.w == 0 {
				c.w = 900
			}
			root, head := c.repo(t)
			p := ev12New(t, root, head, "", ev12Size(c.w, 700))
			p.into(ev12Removed, c.path)
			at, _ := p.seeRemoved(c.a, c.an)
			p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
			p.say("why remove this")
			p.send()
			p.wantOne(ev12Want{path: c.path, first: c.first, last: c.first, quote: c.quote, body: "why remove this", removed: true})
		})
	}
}
