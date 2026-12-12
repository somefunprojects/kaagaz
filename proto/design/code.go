package main

import (
	"go/scanner"
	"go/token"
	"strings"
)

// CodeLine is one row of an excerpt. Kind is ' ' context, '+' added, '-' removed.
// Em are byte ranges (in Text after tab expansion) with inner-diff emphasis.
type CodeLine struct {
	No   int // line number shown (new file; old file for removed rows)
	Kind byte
	Text string
	Em   [][2]int
}

var goTypes = map[string]bool{"string": true, "int": true, "uint64": true, "error": true, "bool": true, "any": true, "byte": true,
	"float64": true, "int32": true, "uint32": true, "struct": false, "Client": true, "Kind": true, "Error": true, "answer": true, "evq": true,
	"Context": true, "Session": true, "Rect": true, "Point": true, "Duration": true, "link": true, "frame": true}

// highlight colours one line of Go. Line by line is enough for a mock.
func highlight(t *Theme, line string) []Span {
	var s scanner.Scanner
	fs := token.NewFileSet()
	f := fs.AddFile("", fs.Base(), len(line))
	s.Init(f, []byte(line), func(token.Position, string) {}, scanner.ScanComments)
	var out []Span
	at := 0
	emit := func(to int, c Color) {
		if to > len(line) {
			to = len(line)
		}
		if to > at {
			out = append(out, Span{line[at:to], c})
			at = to
		}
	}
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		off := f.Offset(pos)
		if off < at { // auto-inserted semicolon
			continue
		}
		emit(off, t.Text)
		n := len(lit)
		if n == 0 {
			n = len(tok.String())
		}
		c := t.Text
		switch {
		case tok == token.COMMENT:
			c = t.Com
		case tok == token.STRING || tok == token.CHAR:
			c = t.Str
		case tok == token.INT || tok == token.FLOAT:
			c = t.Num
		case tok.IsKeyword():
			c = t.Kw
		case tok == token.IDENT && (goTypes[lit] || lit == "nil" || lit == "true" || lit == "false"):
			c = t.Typ
			if lit == "nil" || lit == "true" || lit == "false" {
				c = t.Num
			}
		case tok == token.SEMICOLON && lit == "\n":
			continue
		}
		emit(off+n, c)
	}
	emit(len(line), t.Text)
	return out
}

func untab(s string) string { return strings.ReplaceAll(s, "\t", "    ") }

// codeGeom is the gutter of note 14 §controls: | 8 | numbers 36 | 8 | bar 3 | 13 | code.
const (
	gutNoRight = 44 // right edge of the line numbers
	gutBar     = 52 // left edge of the 3 px change bar
	gutSign    = 59 // centre of the +/- sign in a diff
	gutCode    = 68 // left edge of code
)

// drawCode paints rows at x0 (pane left) from y (top of the first row) clipped to x1.
// bars maps line number to a gutter bar colour. Returns the y after the last row.
func drawCode(g *G, t *Theme, x0, y, x1 float32, lines []CodeLine, bars map[int]Color, diff bool) float32 {
	mono := t.mono(szCode, 400)
	num := t.mono(szMicro, 400)
	cx := x0 + gutCode
	if diff {
		cx += 8
	}
	g.Clip(x0, y, x1, y+float32(len(lines))*lhCode)
	for _, l := range lines {
		text := untab(l.Text)
		base := y + 14
		switch l.Kind {
		case '+':
			g.Fill(x0, y, x1, y+lhCode, t.AddBg)
		case '-':
			g.Fill(x0, y, x1, y+lhCode, t.DelBg)
		}
		for _, e := range l.Em {
			a, b := g.Tw(text[:e[0]], mono), g.Tw(text[:e[1]], mono)
			c := t.AddEm
			if l.Kind == '-' {
				c = t.DelEm
			}
			g.RR(cx+a-1, y+1, cx+b+1, y+lhCode-1, 2, c)
		}
		if l.No > 0 && l.Kind != '-' { // a removed row is not a place in the file: no number
			nc := t.LineNo
			g.TR(x0+gutNoRight, base, itoa(l.No), num, nc)
		}
		if c, ok := bars[l.No]; ok && l.Kind != '-' {
			if c == t.Agent { // the agent's bar is two thin lines; yours is solid
				g.Fill(x0+gutBar, y, x0+gutBar+1, y+lhCode, c)
				g.Fill(x0+gutBar+2, y, x0+gutBar+3, y+lhCode, c)
			} else {
				g.Fill(x0+gutBar, y, x0+gutBar+3, y+lhCode, c)
			}
		}
		if diff && l.Kind == '+' {
			g.Line(1.5, t.Add, P(x0+gutSign+1, y+10), P(x0+gutSign+8, y+10))
			g.Line(1.5, t.Add, P(x0+gutSign+4.5, y+6.5), P(x0+gutSign+4.5, y+13.5))
		}
		if diff && l.Kind == '-' {
			g.Line(1.5, t.Del, P(x0+gutSign+1, y+10), P(x0+gutSign+8, y+10))
		}
		ex := g.Spans(cx, base, highlight(t, text), mono)
		if ex > x1 { // the line runs on: fade its last 24 px into the row's colour
			bg := t.Bg
			switch l.Kind {
			case '+':
				bg = t.AddBg
			case '-':
				bg = t.DelBg
			}
			for k := 0; k < 6; k++ {
				g.Fill(x1-24+float32(k)*4, y, x1-20+float32(k)*4, y+lhCode, A(bg, float64(k+1)/6))
			}
		}
		y += lhCode
	}
	g.Pop()
	return y
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// lines builds context rows from a block of text starting at line number from.
func lines(from int, src string) []CodeLine {
	var out []CodeLine
	for i, s := range strings.Split(strings.Trim(src, "\n"), "\n") {
		out = append(out, CodeLine{No: from + i, Kind: ' ', Text: s})
	}
	return out
}

// diffLines parses rows that start with ' ', '+' or '-' and numbers them: new
// numbers for context and added rows, old numbers for removed rows.
// A pair of «» in a row marks inner-diff emphasis.
func diffLines(newFrom, oldFrom int, src string) []CodeLine {
	var out []CodeLine
	n, o := newFrom, oldFrom
	for _, s := range strings.Split(strings.Trim(src, "\n"), "\n") {
		if s == "" {
			s = " "
		}
		l := CodeLine{Kind: s[0]}
		text := untab(s[1:])
		for {
			a := strings.Index(text, "«")
			if a < 0 {
				break
			}
			text = text[:a] + text[a+len("«"):]
			b := strings.Index(text, "»")
			text = text[:b] + text[b+len("»"):]
			l.Em = append(l.Em, [2]int{a, b})
		}
		l.Text = text
		switch l.Kind {
		case '-':
			l.No = o
			o++
		case '+':
			l.No = n
			n++
		default:
			l.No = n
			n++
			o++
		}
		out = append(out, l)
	}
	return out
}
