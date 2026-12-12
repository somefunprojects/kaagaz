package embed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

type ev12Gesture int

const (
	ev12PressKey   ev12Gesture = iota // press in the line, the comment key
	ev12PressCmdK                     // press in the line, cmd-K (capture on)
	ev12DragKey                       // drag from a to z, the comment key
	ev12BackKey                       // drag from z back to a
	ev12DoubleKey                     // double-click a word
	ev12TripleKey                     // triple-click the line
	ev12Plus                          // point at the line, press +
	ev12PlusDrag                      // drag down the gutter from +
	ev12PlusOnSel                     // drag, then press the selection's +
	ev12GestureEnd                    //
)

type ev12Case struct {
	name      string
	path      string
	base, now string
	noBase    bool // the file is not in the base: added
	a         string
	an        int    // which of the twins, for a removed row
	z         string // where a drag ends, on line last; "" is a's end
	g         ev12Gesture
	w         float32
	first     int
	last      int
	quote     string
	body      string
}

const (
	ev12Base = "alpha old\nkeep one\nsame old\nkeep two\nsame old again\nkeep three\nomega old\n"
	ev12Now  = "alpha new\nkeep one\nsame new\nkeep two\nsame new\nkeep three\nomega new\n"
)

func ev12Cases() []ev12Case {
	edit := func(name, a string, g ev12Gesture, first, last int, quote string) ev12Case {
		return ev12Case{name: name, path: "edit.go", base: ev12Base, now: ev12Now, a: a, g: g, first: first, last: last, quote: quote}
	}
	with := func(c ev12Case, fn func(*ev12Case)) ev12Case { fn(&c); return c }
	return []ev12Case{
		edit("one line", "alpha new", ev12PressKey, 1, 1, "alpha new"),
		edit("cmd-K", "omega new", ev12PressCmdK, 7, 7, "omega new"),
		edit("first line", "alpha", ev12PressKey, 1, 1, "alpha new"),
		edit("last line", "omega", ev12PressKey, 7, 7, "omega new"),
		edit("twice, the first", "same new", ev12PressKey, 3, 3, "same new"),
		edit("twice, the second", "same new", ev12PressKey, 5, 5, "same new"),
		edit("context line", "keep two", ev12PressKey, 4, 4, "keep two"),
		edit("inside a line", "pha ne", ev12DragKey, 1, 1, "pha ne"),
		edit("inside the second twin", "me ne", ev12DragKey, 5, 5, "me ne"),
		with(edit("range", "same new", ev12DragKey, 3, 5, "same new\nkeep two\nsame new"), func(c *ev12Case) { c.z = "same new" }),
		with(edit("range backwards", "same new", ev12BackKey, 3, 5, "same new\nkeep two\nsame new"), func(c *ev12Case) { c.z = "same new" }),
		edit("a word", "omega", ev12DoubleKey, 7, 7, "omega"),
		edit("triple click", "keep two", ev12TripleKey, 4, 4, "keep two\n"),
		edit("plus", "same new", ev12Plus, 5, 5, "same new"),
		edit("plus first line", "alpha", ev12Plus, 1, 1, "alpha new"),
		edit("plus last line", "omega", ev12Plus, 7, 7, "omega new"),
		with(edit("plus drag", "same new", ev12PlusDrag, 3, 5, "same new\nkeep two\nsame new"), func(c *ev12Case) { c.z = "same new" }),
		edit("plus on a selection", "pha ne", ev12PlusOnSel, 1, 1, "pha ne"),
		with(edit("no final newline", "omega", ev12PressKey, 7, 7, "omega new"), func(c *ev12Case) { c.now = strings.TrimSuffix(c.now, "\n") }),
		with(edit("320 px line", "same new", ev12PressKey, 5, 5, "same new"), func(c *ev12Case) { c.w = 320 }),
		with(edit("320 px range", "same new", ev12DragKey, 3, 5, "same new\nkeep two\nsame new"), func(c *ev12Case) { c.w, c.z = 320, "same new" }),
		with(edit("320 px plus", "omega", ev12Plus, 7, 7, "omega new"), func(c *ev12Case) { c.w = 320 }),
		with(edit("path with spaces", "omega", ev12PressKey, 7, 7, "omega new"), func(c *ev12Case) { c.path = "dir with spaces/my file.go" }),
		with(edit("non-ASCII path", "omega", ev12PressKey, 7, 7, "omega new"), func(c *ev12Case) { c.path = "été/日本.go" }),
		with(edit("markdown in the words", "omega", ev12PressKey, 7, 7, "omega new"), func(c *ev12Case) { c.body = "use `x` & \"y\", not <z> — 日本" }),
		{name: "non-ASCII line", path: "u.go", base: "one\ntwo\nthree\n", now: "one\ncafé 日本 naïve\nthree\n", a: "日本", g: ev12PressKey, first: 2, last: 2, quote: "café 日本 naïve"},
		{name: "non-ASCII selection", path: "u.go", base: "one\ntwo\nthree\n", now: "one\ncafé 日本 naïve\nthree\n", a: "é 日本 na", g: ev12DragKey, first: 2, last: 2, quote: "é 日本 na"},
		{name: "tabs line", path: "t.go", base: "one\n\told()\nthree\n", now: "one\n\t\tfresh()\nthree\n", a: "fresh()", g: ev12PressKey, first: 2, last: 2, quote: "\t\tfresh()"},
		{name: "tabs inside", path: "t.go", base: "one\n\told()\nthree\n", now: "one\n\tx\ty = fresh()\nthree\n", a: "fresh()", g: ev12DragKey, first: 2, last: 2, quote: "fresh()"},
		{name: "CRLF line", path: "c.go", base: "one\r\ntwo\r\nthree\r\n", now: "one\r\nfresh\r\nthree\r\n", a: "fresh", g: ev12PressKey, first: 2, last: 2, quote: "fresh"},
		{name: "CRLF range", path: "c.go", base: "one\r\ntwo\r\nthree\r\nfour\r\n", now: "one\r\nfresh\r\nnewer\r\nfour\r\n", a: "fresh", z: "newer", g: ev12DragKey, first: 2, last: 3, quote: "fresh\r\nnewer"},
		{name: "trailing tab", path: "t.go", base: "one\ntwo\nthree\n", now: "one\nfresh()\t\nthree\n", a: "fresh()", g: ev12PressKey, first: 2, last: 2, quote: "fresh()\t"},
		{name: "look-alike letters", path: "l.go", base: "one\ntwo\nthree\n", now: "one\nfresh п\u0430ss\nthree\n", a: "fresh", g: ev12PressKey, first: 2, last: 2, quote: "fresh п\u0430ss"},
		{name: "last line without a final newline changed", path: "n.go", base: "one\ntwo\nthree", now: "one\ntwo\nfresh", a: "fresh", g: ev12PressKey, first: 3, last: 3, quote: "fresh"},
		{name: "Go file, one line", path: "pkg/one.go", base: "package pkg\n\nfunc One() int {\n\treturn 1\n}\n", now: "package pkg\n\nfunc One() int {\n\treturn 100\n}\n", a: "return 100", g: ev12PressKey, first: 4, last: 4, quote: "\treturn 100"},
		{name: "Go file, range", path: "pkg/one.go", base: "package pkg\n\nfunc One() int {\n\treturn 1\n}\n", now: "package pkg\n\nfunc One() int {\n\tv := 100\n\treturn v\n}\n", a: "v := 100", z: "return v", g: ev12DragKey, first: 4, last: 5, quote: "v := 100\n\treturn v"},
		{name: "added first line", path: "added.go", noBase: true, now: "brand new\nsecond\nthird\n", a: "brand new", g: ev12PressKey, first: 1, last: 1, quote: "brand new"},
		{name: "added last line", path: "added.go", noBase: true, now: "brand new\nsecond\nthird\n", a: "third", g: ev12PressKey, first: 3, last: 3, quote: "third"},
		{name: "added range", path: "added.go", noBase: true, now: "brand new\nsecond\nthird\n", a: "brand new", z: "third", g: ev12DragKey, first: 1, last: 3, quote: "brand new\nsecond\nthird"},
	}
}

func (c ev12Case) repo(t *testing.T) (root, head string) {
	base := map[string]string{}
	if !c.noBase {
		base[c.path] = c.base
	}
	return ev12Repo(t, base, map[string]string{c.path: c.now})
}

// plusAt is where + is painted for line (from 1) on surface s.
func (p *ev12) plusAt(s ev12Surface, line int) port.Point {
	p.t.Helper()
	var at port.Point
	waitFor(p.t, "the + on the line", func() bool {
		ok := false
		p.ui(func(ws *ui.Workspace) {
			var l int
			var shown bool
			if s == ev12Multi {
				_, l, at, _, shown = ws.MultibufferCommentButton()
			} else {
				l, at, _, shown = ws.CommentButton()
			}
			ok = shown && l == line
		})
		return ok
	})
	return at
}

func (p *ev12) gesture(s ev12Surface, c ev12Case) {
	p.t.Helper()
	var a, end port.Point
	if c.z != "" {
		a, end = p.seeRange(c.first, c.a, c.last, c.z)
	} else {
		a, end = p.seeLine(c.first, c.a)
	}
	mid := port.Point{X: a.X + 10, Y: a.Y}
	switch c.g {
	case ev12PressKey, ev12PressCmdK:
		p.press(mid, 1, 0)
	case ev12DragKey, ev12PlusOnSel:
		p.drag(a, end)
	case ev12BackKey:
		p.drag(end, a)
	case ev12DoubleKey:
		p.press(mid, 1, 0)
		p.press(mid, 2, 0)
	case ev12TripleKey:
		p.press(mid, 1, 0)
		p.press(mid, 2, 0)
		p.press(mid, 3, 0)
	case ev12Plus, ev12PlusDrag:
		p.sf.event(port.PointerEvent{Kind: port.PointerMove, Pos: mid})
		p.frame()
	}
	switch c.g {
	case ev12Plus:
		p.press(p.plusAt(s, c.first), 1, 0)
	case ev12PlusDrag:
		at := p.plusAt(s, c.first)
		p.drag(at, port.Point{X: at.X, Y: end.Y})
	case ev12PlusOnSel:
		p.press(p.plusAt(s, c.first), 1, 0)
	case ev12PressCmdK:
		p.cmdK()
	default:
		p.commentKey()
	}
}

func ev12RunSurface(t *testing.T, s ev12Surface) {
	for _, c := range ev12Cases() {
		plus := c.g == ev12Plus || c.g == ev12PlusDrag || c.g == ev12PlusOnSel
		if plus && s == ev12Review {
			continue // the review pane has no + (ui/DECISIONS.md, R47.7): cmd-K is its gesture
		}
		t.Run(c.name, func(t *testing.T) {
			root, head := c.repo(t)
			w := c.w
			if w == 0 {
				w = 900
			}
			p := ev12New(t, root, head, "", ev12Size(w, 700))
			p.into(s, c.path)
			p.gesture(s, c)
			body := c.body
			if body == "" {
				body = "please look at this"
			}
			p.say(body)
			p.send()
			quote := c.quote
			if c.g == ev12TripleKey && s == ev12Review {
				quote = strings.TrimSuffix(quote, "\n") // the excerpt ends with that line: what is selected ends there
			}
			p.wantOne(ev12Want{path: c.path, first: c.first, last: c.last, quote: quote, body: body})
		})
	}
}

func TestEv12ReachFilePane(t *testing.T)    { ev12RunSurface(t, ev12File) }
func TestEv12ReachMultibuffer(t *testing.T) { ev12RunSurface(t, ev12Multi) }
