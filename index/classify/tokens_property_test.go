package classify_test

import (
	"bytes"
	"go/scanner"
	"go/token"
	"math/rand"
	"testing"

	"github.com/somefunprojects/kaagaz/index/classify"
)

// TestTokensMatchScanner: over random sources rich in the bytes that end or
// bend tokens (/, *, `, quotes, \, CR, LF, NUL, invalid UTF-8, BOM), every
// span is a go/scanner string, char or comment token: it starts at the
// token's position, holds exactly the literal's bytes apart from carriage
// returns, and only whitespace lies between its end and the next token.
func TestTokensMatchScanner(t *testing.T) {
	l, ok := classify.For("x.go")
	if !ok {
		t.Fatal("no Go")
	}
	alphabet := []string{"/", "*", "`", "\"", "'", "\\", "\r", "\n", " ", "a", "x", "\x00", "\xff", "\xef\xbb\xbf", "/*", "*/", "//", "\r\n", "package p\n"}
	rng := rand.New(rand.NewSource(1))
	for iter := 0; iter < 20000; iter++ {
		var b bytes.Buffer
		for n := rng.Intn(40); n > 0; n-- {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		src := b.Bytes()
		spans := l.Tokens(src)
		var s scanner.Scanner
		fset := token.NewFileSet()
		f := fset.AddFile("", fset.Base(), len(src))
		s.Init(f, src, nil, scanner.ScanComments)
		type tk struct {
			off int
			tok token.Token
			lit string
		}
		var toks []tk
		for {
			pos, tok, lit := s.Scan()
			toks = append(toks, tk{f.Offset(pos), tok, lit})
			if tok == token.EOF {
				break
			}
		}
		si := 0
		for i, x := range toks {
			if x.tok != token.STRING && x.tok != token.CHAR && x.tok != token.COMMENT {
				continue
			}
			if si >= len(spans) {
				t.Fatalf("src %q: no span for token %v %q at %d", src, x.tok, x.lit, x.off)
			}
			sp := spans[si]
			si++
			if sp.Start != x.off {
				t.Fatalf("src %q: span %v, token at %d", src, sp, x.off)
			}
			if got, want := noCR(src[sp.Start:sp.End]), noCR([]byte(x.lit)); !bytes.Equal(got, want) {
				t.Fatalf("src %q: span %v holds %q, literal %q", src, sp, src[sp.Start:sp.End], x.lit)
			}
			// The next real token: an automatic semicolon ("\n") may be
			// placed at a newline inside a block comment.
			j := i + 1
			for toks[j].tok == token.SEMICOLON && toks[j].lit == "\n" {
				j++
			}
			next := toks[j].off
			if next < sp.End {
				t.Fatalf("src %q: span %v runs past the next token at %d", src, sp, next)
			}
			for _, c := range src[sp.End:next] {
				if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
					t.Fatalf("src %q: span %v ends early: %q before the next token", src, sp, src[sp.End:next])
				}
			}
		}
		if si != len(spans) {
			t.Fatalf("src %q: %d spans, %d tokens", src, len(spans), si)
		}
	}
}

func noCR(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r"), nil) }
