// Package goscan is the token source for Go: go/scanner over the whole file
// at one revision, with names classed by the syntax of that one file
// (classes.go). Its limits: no types are checked (pkg.X is a field unless
// called or in a type position, and T(x) is a call), a full rescan per
// revision, and after an unterminated string or comment the rest is one
// token. Over ClassBytes, names are not classed.
package goscan

import (
	"bytes"
	"context"
	"go/scanner"
	"go/token"
	"strings"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/syntax"
)

// Note is the limit every result of this source states.
const Note = "Go colours are from this file's syntax only"

// NoteLexical is the note of a file over ClassBytes.
const NoteLexical = "Go colours are lexical only: the file is too large to class names"

// ClassBytes is the largest text whose names are classed (parsed); above
// it the scan is lexical only, so that a scan stays well under
// syntax.SlowScan (view/DECISIONS.md). A variable so that tests can lower it.
var ClassBytes = 192 << 10

// Source implements syntax.Source for .go files.
type Source struct{}

func (Source) Handles(path string) bool { return strings.HasSuffix(path, ".go") }

// tok is one token the scanner returned; inserted semicolons are kept, as
// neighbours for the per-line rules, but never painted.
type tok struct {
	off int
	tok token.Token
	lit string
}

func (Source) Scan(ctx context.Context, snap *buffer.Snapshot, _ syntax.Tokens) (syntax.Tokens, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	src := []byte(snap.Text().String())
	var parsed []uint8
	ok, classes, note := false, len(src) <= ClassBytes, Note
	if classes {
		parsed, ok = parseClasses(src)
	} else {
		note = NoteLexical
	}
	spans := make([]syntax.Span, 0, len(src)/8)
	emit := func(t tok, name syntax.Class) {
		c, length := name, tokEnd(src, t)-t.off
		switch tk := t.tok; {
		case tk == token.SEMICOLON && t.lit != ";":
			return // inserted by the scanner: not in the text
		case tk.IsKeyword():
			c = syntax.Keyword
		case tk == token.STRING, tk == token.CHAR:
			c = syntax.String
		case tk == token.COMMENT:
			c = syntax.Comment
		case tk == token.INT, tk == token.FLOAT, tk == token.IMAG:
			c = syntax.Number
		case tk.IsOperator():
			c, length = syntax.Punct, len(tk.String())
		case tk != token.IDENT: // ILLEGAL: plain
			return
		}
		if to := min(t.off+length, len(src)); to > t.off && c != syntax.Plain {
			spans = append(spans, syntax.Span{From: t.off, To: to, Class: c})
		}
	}
	var toks []tok // kept only when names are classed
	if err := scanToks(ctx, src, func(t tok) {
		if classes {
			toks = append(toks, t)
		} else {
			emit(t, syntax.Plain)
		}
	}); err != nil {
		return nil, err
	}
	var names []syntax.Class // per-line rules, for a file that did not parse
	if classes && !ok {
		names = lineClasses(toks)
	}
	for i, t := range toks {
		var c syntax.Class
		if names != nil {
			c = names[i]
		}
		if t.tok == token.IDENT && parsed[t.off] != 0 {
			c = syntax.Class(parsed[t.off] - 1) // what the parser placed wins
		}
		emit(t, c)
	}
	return syntax.NewTokens(snap.Rev(), spans, note), nil
}

// scanToks calls f with each token of src, in order, checking ctx every 4096.
func scanToks(ctx context.Context, src []byte, f func(tok)) error {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var sc scanner.Scanner
	sc.Init(file, src, func(token.Position, string) {}, scanner.ScanComments)
	for n := 0; ; n++ {
		if n&0xfff == 0xfff {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		pos, tk, lit := sc.Scan()
		if tk == token.EOF {
			return nil
		}
		f(tok{file.Offset(pos), tk, lit})
	}
}

// tokEnd is the end of t in src. go/scanner drops each "\r" from a raw
// string's and a comment's literal, so in a CRLF file the literal is
// shorter than its text: the end is then found in src (the closing "`",
// "*/" or the line's end; the end of src if none).
func tokEnd(src []byte, t tok) int {
	end := min(t.off+len(t.lit), len(src))
	if t.tok != token.STRING && t.tok != token.COMMENT || string(src[t.off:end]) == t.lit {
		return end
	}
	var close string
	from := t.off + 1
	switch {
	case strings.HasPrefix(t.lit, "`"):
		close = "`"
	case strings.HasPrefix(t.lit, "/*"):
		close, from = "*/", t.off+2
	default: // a // comment: to the line's end
		close = "\n"
	}
	i := bytes.Index(src[from:], []byte(close))
	if i < 0 {
		return len(src)
	}
	if close == "\n" {
		return from + i
	}
	return from + i + len(close)
}

// Literals is the String and Comment spans of src, in order: the bytes
// Scan colours as strings (strings and runes) and comments, by the same
// tokens, at any size (they are lexical: the names' classes are not
// read). For what is not painted (the results' groups, ui/results.go).
func Literals(ctx context.Context, src []byte) ([]syntax.Span, error) {
	var spans []syntax.Span
	err := scanToks(ctx, src, func(t tok) {
		c := syntax.String
		switch t.tok {
		case token.STRING, token.CHAR:
		case token.COMMENT:
			c = syntax.Comment
		default:
			return
		}
		if to := tokEnd(src, t); to > t.off {
			spans = append(spans, syntax.Span{From: t.off, To: to, Class: c})
		}
	})
	return spans, err
}

// ScanDecl returns the syntax spans of one Go top-level declaration line (as
// shown in an item heading, possibly cut with a trailing "…"), using the same
// scanner and AST name classer as Scan.
func ScanDecl(line string) []syntax.Span {
	body := strings.TrimSuffix(line, "…")
	if body == "" {
		return nil
	}
	const prefix = "package p\n"
	src := make([]byte, len(prefix)+len(body)+1)
	copy(src, prefix)
	copy(src[len(prefix):], body)
	src[len(src)-1] = '\n'
	parsed, ok := parseClasses(src)
	var toks []tok
	_ = scanToks(context.Background(), src, func(t tok) {
		toks = append(toks, t)
	})
	var names []syntax.Class
	if !ok {
		names = lineClasses(toks)
	}
	spans := make([]syntax.Span, 0, len(toks))
	for i, t := range toks {
		if t.off < len(prefix) {
			continue
		}
		var c syntax.Class
		if names != nil {
			c = names[i]
		}
		if t.tok == token.IDENT && parsed[t.off] != 0 {
			c = syntax.Class(parsed[t.off] - 1)
		}
		length := tokEnd(src, t) - t.off
		switch tk := t.tok; {
		case tk == token.SEMICOLON && t.lit != ";":
			continue
		case tk.IsKeyword():
			c = syntax.Keyword
		case tk == token.STRING, tk == token.CHAR:
			c = syntax.String
		case tk == token.COMMENT:
			c = syntax.Comment
		case tk == token.INT, tk == token.FLOAT, tk == token.IMAG:
			c = syntax.Number
		case tk.IsOperator():
			c, length = syntax.Punct, len(tk.String())
		case tk != token.IDENT:
			continue
		}
		from := t.off - len(prefix)
		to := min(from+length, len(body))
		if to > from && c != syntax.Plain {
			spans = append(spans, syntax.Span{From: from, To: to, Class: c})
		}
	}
	return spans
}
