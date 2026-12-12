package classify_test

import (
	"runtime"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/classify"
)

func goLang(t *testing.T) classify.Lang {
	t.Helper()
	l, ok := classify.For("x.go")
	if !ok {
		t.Fatal("no Go")
	}
	return l
}

// TestZZReviewSearchTokenClasses: the class at the hit must be the class
// go/scanner gives that byte.
func TestZZReviewSearchTokenClasses(t *testing.T) {
	l := goLang(t)
	cases := []struct {
		name, src, at string
		want          classify.Token
	}{
		// "/*/" opens a block comment; its "*/" is not a close.
		{"block comment opened by /*/", "package p\n/*/ MARK */\nvar x int\n", "MARK", classify.TokenComment},
		// Carriage returns inside a line comment (old Mac line ends): the
		// scanner strips them from the literal, so a span built from the
		// literal's length ends early.
		{"line comment with inner CRs", "package p\n// a\r\r\r\rMARK\nvar x int\n", "MARK", classify.TokenComment},
		{"raw string over lines", "package p\nvar s = `a\nb MARK`\n", "MARK", classify.TokenString},
		{"rune literal", "package p\nvar r = 'M'\n", "'M'", classify.TokenString},
		{"block comment over lines", "package p\n/* a\n * b\n MARK */\n", "MARK", classify.TokenComment},
		{"build tag line", "//go:build MARK\n\npackage p\n", "MARK", classify.TokenComment},
		{"code after a comment", "package p\n/* x */ var MARK int\n", "MARK", classify.TokenCode},
	}
	for _, c := range cases {
		off := strings.Index(c.src, c.at)
		if got := classify.At(l.Tokens([]byte(c.src)), off); got != c.want {
			t.Errorf("%s: class at %q = %v, want %v", c.name, c.at, got, c.want)
		}
	}
}

// TestZZReviewSearchTokensLinear: tokenizing must not copy the rest of the
// file for every raw string or block comment (string(src[start:]) per
// token is quadratic in the file size). Measured in bytes allocated, not
// time: a 256 KB file of 17k small raw strings and comments must not allocate gigabytes.
func TestZZReviewSearchTokensLinear(t *testing.T) {
	l := goLang(t)
	var b strings.Builder
	b.WriteString("package p\n\nvar _ = []string{\n")
	for b.Len() < 1<<18 {
		b.WriteString("\t`ab`, /* c */\n")
	}
	b.WriteString("}\n")
	src := []byte(b.String())
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	spans := l.Tokens(src)
	runtime.ReadMemStats(&after)
	if len(spans) < 1000 {
		t.Fatalf("only %d spans", len(spans))
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 64<<20 {
		t.Errorf("tokenizing a %d-byte file allocated %d MB (quadratic copy of the rest of the file per token)", len(src), alloc>>20)
	}
}
