// Package classify holds the per-language rules of the search layer as
// data: which paths are tests, and which bytes are code, strings or
// comments (R38). A language without rules is "unknown": every byte is
// code, nothing is a test, and results say so.
package classify

import (
	"go/scanner"
	"go/token"
	"path"
	"strings"
)

// Token is the class of the token at a position.
type Token uint8

const (
	TokenCode Token = iota
	TokenString
	TokenComment
)

func (t Token) String() string {
	switch t {
	case TokenString:
		return "string"
	case TokenComment:
		return "comment"
	}
	return "code"
}

// Span is a byte range [Start, End) of one token class. Bytes outside
// every span are code.
type Span struct {
	Start, End int
	Token      Token
}

// Lang is one language's rules.
type Lang struct {
	Name     string
	Exts     []string                // with the dot, lower case
	TestPath func(rel string) bool   // nil: no path is a test
	Tokens   func(src []byte) []Span // nil: every byte is code; spans sorted, disjoint
}

// Classified reports whether the language has token rules.
func (l Lang) Classified() bool { return l.Tokens != nil }

// Langs is the table of known languages. Adding a language is adding a row.
var Langs = []Lang{
	{Name: "Go", Exts: []string{".go"}, TestPath: goTestPath, Tokens: goTokens},
}

// For returns the language of rel by its extension. ok is false for an
// unknown one; the returned Lang then has Name set to the extension (or the
// base name when there is none) and no rules.
func For(rel string) (Lang, bool) {
	ext := strings.ToLower(path.Ext(rel))
	for _, l := range Langs {
		for _, e := range l.Exts {
			if e == ext {
				return l, true
			}
		}
	}
	if ext == "" {
		return Lang{Name: path.Base(rel)}, false
	}
	return Lang{Name: ext}, false
}

// goTestPath: *_test.go, or any file under a testdata directory.
func goTestPath(rel string) bool {
	if strings.HasSuffix(rel, "_test.go") {
		return true
	}
	for _, seg := range strings.Split(path.Dir(rel), "/") {
		if seg == "testdata" {
			return true
		}
	}
	return false
}

// goTokens scans src with go/scanner (comments kept, errors ignored: a
// broken file still gets the spans the scanner finds). A span is exactly
// the scanner's token: it starts at the token's position, and its end is
// found by walking the source until every byte of the scanner's literal
// other than a carriage return is consumed (the scanner drops some \r from
// comment and raw string literals, never anything else); a line comment
// then runs on over the \r it dropped before its newline. Work is linear in
// the file: nothing is copied per token beyond the scanner's own literal.
func goTokens(src []byte) []Span {
	var s scanner.Scanner
	fset := token.NewFileSet()
	f := fset.AddFile("", fset.Base(), len(src))
	s.Init(f, src, func(token.Position, string) {}, scanner.ScanComments)
	var out []Span
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		var class Token
		switch tok {
		case token.STRING, token.CHAR:
			class = TokenString
		case token.COMMENT:
			class = TokenComment
		default:
			continue
		}
		start := f.Offset(pos)
		out = append(out, Span{start, tokenEnd(src, start, lit, tok == token.COMMENT && strings.HasPrefix(lit, "//")), class})
	}
	return out
}

// tokenEnd is the end offset of the token at start whose literal (as the
// scanner returned it) is lit.
func tokenEnd(src []byte, start int, lit string, lineComment bool) int {
	need := len(lit) - strings.Count(lit, "\r")
	end := start
	for need > 0 && end < len(src) {
		if src[end] != '\r' {
			need--
		}
		end++
	}
	if lineComment {
		for end < len(src) && src[end] == '\r' {
			end++
		}
	}
	return end
}

// At returns the token class at byte offset off, given spans sorted by
// start.
func At(spans []Span, off int) Token {
	lo, hi := 0, len(spans)
	for lo < hi {
		m := (lo + hi) / 2
		if spans[m].End <= off {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo < len(spans) && spans[lo].Start <= off && off < spans[lo].End {
		return spans[lo].Token
	}
	return TokenCode
}
