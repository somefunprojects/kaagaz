//go:build darwin || cgo

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

const wrapProse = `# Soft wrap

Lines wider than the window continue on the next row. A row ends at the last space that fits, and the space stays at the end of the row it closes, so no row begins with one. The line number stands beside the first row only.

  - A list item that is indented keeps its indentation on the rows that follow: they hang under the first character of the item, not under the margin, which is what makes a wrapped list still read as a list.
    - And one level deeper, to show that the hanging indent follows the line's own indentation however far in it is, up to half the width of the row.

Averyveryveryverylongwordwithnospacesinitatallthatiswiderthanthewholerowhastobebrokensomewhereandisbrokenbeforethefirstcharacterthatdoesnotfit and then the text goes on as before.

日本語の文章は単語の間に空白がありません。そのため行はどの文字の間でも折り返せますが、句読点や閉じ括弧「」は行頭に来ません。漢字とかなが混ざった長い段落でも、折り返しは幅に合わせて自然に行われます。Emoji too: 😀 👍🏽 👨‍👩‍👧 🇳🇱 🎉 🚀 🌍 ✨ 🔥 💡 📚 🧪 🛠️ 🧭 🗺️ 🏔️ 🌊 🌲 🍎 🍞 ☕ 🎵 🎨 🧵 🪡 mixed with words and 漢字 in one line.

The last paragraph is short.
`

// runWrapShots shows soft wrap: prose, hanging indents, a long word, CJK
// and emoji, selections and carets on wrapped rows, a narrow window, code,
// a line past the long-line limit, and an agent's edit above a wrapped
// view.
func runWrapShots(dir string, n *int, code string, font port.FontSpec, sys bool) error {
	lineH := float32(int(font.Size*1.5 + 0.5))
	s, ed, err := newShooter(dir, n, wrapProse, font, sys)
	if err != nil {
		return err
	}
	defer s.o.Release()
	ed.Wrap = true
	click := func(x, y float32, clicks int) {
		p := port.Point{X: x, Y: y}
		s.o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: clicks}, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	}
	row := func(i int) float32 { return float32(i)*lineH + lineH/2 }
	steps := []struct {
		name string
		do   func()
	}{
		{"wrap-prose", nil},
		{"wrap-selection-across-rows", func() {
			s.o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 420, Y: row(2)}, Clicks: 1})
			s.o.Send(port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: 700, Y: row(7)}})
			s.o.Send(port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 700, Y: row(7)}})
		}},
		{"wrap-caret-at-row-end", func() { // End: the caret stays on the row it was on
			click(300, row(2), 1)
			s.keys(port.KeyEnd, 0, 1)
		}},
		{"wrap-caret-at-next-row-start", func() { // the same offset, reached from the left: the next row's start
			s.keys(port.KeyLeft, 0, 1)
			s.keys(port.KeyRight, 0, 1)
		}},
		{"wrap-caret-in-hanging-row", func() {
			click(400, row(7), 1)
			s.keys(port.KeyHome, 0, 1)
		}},
		{"wrap-select-rows-with-shift-down", func() {
			click(500, row(12), 1)
			s.keys(port.KeyDown, port.ModShift, 3)
		}},
		{"wrap-cjk-emoji-caret", func() {
			click(600, row(16), 1)
			s.keys(port.KeyEnd, 0, 1)
		}},
	}
	for _, st := range steps {
		if st.do != nil {
			st.do()
		}
		if _, err := s.shot(st.name); err != nil {
			return err
		}
	}
	// narrower, same state: the rows break again around the first visible one
	if err := s.o.Resize(520, shotH); err != nil {
		return err
	}
	if _, err := s.shot("wrap-narrow"); err != nil {
		return err
	}
	s.o.Send(port.ScrollEvent{Delta: port.Point{Y: 14*lineH + 8}})
	if _, err := s.shot("wrap-narrow-scrolled-into-a-paragraph"); err != nil {
		return err
	}
	if err := s.o.Resize(300, shotH); err != nil {
		return err
	}
	if _, err := s.shot("wrap-very-narrow"); err != nil {
		return err
	}
	ed.WrapIndent = -1
	if _, err := s.shot("wrap-very-narrow-no-hanging-indent"); err != nil {
		return err
	}

	// code, wrapped: continuation rows hang under the statement
	c, ced, err := newShooter(dir, n, code, font, sys)
	if err != nil {
		return err
	}
	defer c.o.Release()
	ced.Wrap = true
	if err := c.o.Resize(560, shotH); err != nil {
		return err
	}
	if _, err := c.shot("wrap-code-narrow"); err != nil {
		return err
	}
	// an agent's edit above a view that starts inside a wrapped line
	c.o.Send(port.ScrollEvent{Delta: port.Point{Y: 37*lineH + 9}})
	before, err := c.shot("wrap-agent-above-before")
	if err != nil {
		return err
	}
	c.o.Send(key(port.KeyF2, 0))
	after, err := c.shot("wrap-agent-above-after")
	if err != nil {
		return err
	}
	moved, noise := textDiff(before, after)
	fmt.Printf("   F2 with soft wrap: %d text-area pixels changed (plus %d within rounding noise)\n", moved, noise)

	// a line past the long-line limit: wrapped piece by piece
	long := "intro\n" + strings.Repeat("the quick brown fox jumps over the lazy dog 0123456789 ", 200) + "\nafter the long line\n"
	l, led, err := newShooter(dir, n, long, font, sys)
	if err != nil {
		return err
	}
	defer l.o.Release()
	led.Wrap = true
	if _, err := l.shot("wrap-long-line-pieces"); err != nil {
		return err
	}
	l.keys(port.KeyDown, port.ModCmd, 1)
	if _, err = l.shot("wrap-long-line-end"); err != nil {
		return err
	}

	// long lines that are not one phrase repeated: prose, Devanagari and
	// CJK, each one line of some 9 KB, wrapped and then not
	for _, tc := range []struct{ name, text string }{
		{"prose", variedLine(longWords, 9000, " ")},
		{"devanagari", variedLine(devaWords, 9000, " ")},
		{"cjk", variedLine(cjkWords, 9000, "")},
	} {
		w, wed, err := newShooter(dir, n, "intro\n"+tc.text+"\nafter the long line\n", font, sys)
		if err != nil {
			return err
		}
		wed.Wrap = true
		if _, err := w.shot("wrap-long-" + tc.name); err != nil {
			w.o.Release()
			return err
		}
		w.o.Send(port.ScrollEvent{Delta: port.Point{Y: 30 * lineH}})
		if _, err := w.shot("wrap-long-" + tc.name + "-further"); err != nil {
			w.o.Release()
			return err
		}
		wed.Wrap = false
		w.o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 300, Y: lineH * 1.5}, Clicks: 1}, port.PointerEvent{Kind: port.PointerRelease})
		w.keys(port.KeyEnd, 0, 1)
		w.keys(port.KeyLeft, 0, 40)
		_, err = w.shot("long-" + tc.name + "-unwrapped-near-the-end")
		w.o.Release()
		if err != nil {
			return err
		}
	}
	return runIMEShots(dir, n, font, sys)
}

var (
	longWords = strings.Fields("the quick brown fox jumps over a lazy dog while seventeen improbable zeppelins drift past an unremarkable lighthouse, and nobody at all minds; it is Tuesday")
	devaWords = strings.Fields("नमस्ते दुनिया कैसे हो आज मौसम बहुत अच्छा है और हम सब यहाँ एक लंबी पंक्ति लिख रहे हैं जिसमें कई शब्द क्षत्रिय ज्ञान श्री विद्यार्थी")
	cjkWords  = strings.Fields("日本語 の 文章 は 単語 の 間 に 空白 が ありません。 漢字 と かな が 混ざった 長い 段落 でも、 折り返し は 幅 に 合わせて 自然 に 行われます。")
)

// variedLine is one line of about n bytes made of words in an order that
// does not repeat.
func variedLine(words []string, n int, sep string) string {
	var sb strings.Builder
	for i, k := 0, uint32(7); sb.Len() < n; i++ {
		k = k*1664525 + 1013904223
		sb.WriteString(words[int(k>>16)%len(words)])
		sb.WriteString(sep)
	}
	return strings.TrimSpace(sb.String())
}

// runIMEShots shows an input method composing with three cursors: the main
// one composes, the others wait, and the commit reaches all three.
func runIMEShots(dir string, n *int, font port.FontSpec, sys bool) error {
	lineH := float32(int(font.Size*1.5 + 0.5))
	text := "alpha = \nbeta  = \ngamma = \n\nThree cursors; the input method composes at the last one.\n"
	s, ed, err := newShooter(dir, n, text, font, sys)
	if err != nil {
		return err
	}
	defer s.o.Release()
	s.o.Frame(time.Now()) // nothing is laid out, and no click lands, before the first frame
	for i, m := range []port.Mods{0, port.ModAlt, port.ModAlt} {
		p := port.Point{X: 700, Y: float32(i)*lineH + lineH/2}
		s.o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Mods: m}, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	}
	ti := ed.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(min(a, b), max(a, b), "k") // the platform types the first letter as plain text
	_, h := ti.Selection()
	ti.SetMarkedRange(h-1, h) // and then says it is composing it
	if _, err := s.shot("ime-three-cursors-composing-k"); err != nil {
		return err
	}
	ms, me, _ := ti.MarkedRange()
	ti.ReplaceText(ms, me, "かんじ")
	_, h = ti.Selection()
	ti.SetMarkedRange(h-3, h)
	if _, err := s.shot("ime-three-cursors-composing-kana"); err != nil {
		return err
	}
	ms, me, _ = ti.MarkedRange()
	ti.ReplaceText(ms, me, "漢字")
	ti.SetMarkedRange(0, 0)
	_, err = s.shot("ime-three-cursors-committed")
	return err
}
