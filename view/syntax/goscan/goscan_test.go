package goscan

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view/syntax"
)

func scan(t *testing.T, src string) (syntax.Tokens, []syntax.Span) {
	t.Helper()
	b := buffer.New(rope.FromString(src), buffer.Options{})
	tk, err := Source{}.Scan(context.Background(), b.Snapshot(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []syntax.Span
	end := 0
	tk.Spans(0, len(src), func(sp syntax.Span) {
		if sp.From < end || sp.To <= sp.From || sp.To > len(src) {
			t.Fatalf("bad span %+v after %d", sp, end)
		}
		end = sp.To
		out = append(out, sp)
	})
	return tk, out
}

func classOf(src string, spans []syntax.Span, word string) syntax.Class {
	i := strings.Index(src, word)
	for _, sp := range spans {
		if sp.From <= i && i+len(word) <= sp.To {
			return sp.Class
		}
	}
	return syntax.Plain
}

func TestClasses(t *testing.T) {
	src := "package p\n\n// a note\nfunc f() string {\n\tx := 42 + 'c'\n\treturn \"if\" + `raw`\n}\n"
	tk, spans := scan(t, src)
	if tk.Note() != Note || !(Source{}).Handles("a/b.go") || (Source{}).Handles("a.md") {
		t.Fatal("note or Handles")
	}
	for word, want := range map[string]syntax.Class{
		"package": syntax.Keyword, "func": syntax.Keyword, "return": syntax.Keyword,
		"// a note": syntax.Comment, "42": syntax.Number, "'c'": syntax.String,
		"\"if\"": syntax.String, "`raw`": syntax.String, ":=": syntax.Punct, "{": syntax.Punct,
		"string": syntax.Type, "x": syntax.Plain,
	} {
		if got := classOf(src, spans, word); got != want {
			t.Errorf("%q: class %d, want %d", word, got, want)
		}
	}
	for _, sp := range spans { // no span for an inserted semicolon
		if src[sp.From:sp.To] == "\n" {
			t.Fatalf("span over a newline: %+v", sp)
		}
	}
}

func TestBrokenAndTruncated(t *testing.T) {
	for _, src := range []string{
		"package p\nfunc f() { s := \"never closed\n\treturn\n}\n",
		"package p\n/* never closed\nfunc f() {}\n",
		"package p\nfunc f() { x := `raw never closed\nmore",
		"func ( { ] \x00 @ $ é 'ab",
		"package p\nfunc",
		"",
	} {
		_, spans := scan(t, src)
		if strings.HasPrefix(src, "package") && classOf(src, spans, "package") != syntax.Keyword {
			t.Errorf("%q: no keyword", src)
		}
	}
	src := "package p\n/* never closed\nfunc f() {}\n"
	_, spans := scan(t, src)
	if classOf(src, spans, "func f") != syntax.Comment {
		t.Error("the rest after an unterminated comment is not one comment token")
	}
}

func TestCancel(t *testing.T) {
	b := buffer.New(rope.FromString("package p\n"+strings.Repeat("var x = 1\n", 5000)), buffer.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Source{}).Scan(ctx, b.Snapshot(), nil); err == nil {
		t.Fatal("a cancelled scan of a large file returned tokens")
	}
}
