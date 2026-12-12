package goscan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/view/syntax"
)

// Literals is exactly the bytes Scan colours String or Comment: the same
// classes the results group hits by, over this package's own files and
// the cases of a broken file.
func TestLiteralsAreScansStringsAndComments(t *testing.T) {
	srcs := []string{
		"package a\n// c\nvar s = `x\ny` + \"q\\\"\" + 'r' /* b\n */\n",
		"package a\nvar s = \"unterminated\nfunc f() {}\n",
		"package a\n/* open comment\nfunc f() {}\n",
		"package a\r\n// c\r\nvar s = `x\r\ny\r\n` /* b\r\nc */ + \"q\"\r\n",
		"package a\r\nvar s = `open\r\nraw\r\n",
	}
	fs, _ := filepath.Glob("*.go")
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, string(b))
	}
	for _, src := range srcs {
		_, spans := scan(t, src)
		want := make([]syntax.Class, len(src))
		for _, sp := range spans {
			if sp.Class == syntax.String || sp.Class == syntax.Comment {
				for i := sp.From; i < sp.To; i++ {
					want[i] = sp.Class
				}
			}
		}
		lits, err := Literals(context.Background(), []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		got := make([]syntax.Class, len(src))
		end := 0
		for _, sp := range lits {
			if sp.From < end || sp.To <= sp.From {
				t.Fatalf("spans not sorted and disjoint: %+v after %d", sp, end)
			}
			end = sp.To
			for i := sp.From; i < sp.To; i++ {
				got[i] = sp.Class
			}
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("byte %d (%q): Literals %v, Scan %v", i, src[max(0, i-10):min(len(src), i+10)], got[i], want[i])
			}
		}
	}
}

// In a CRLF file a raw string and a block comment span their whole text,
// carriage returns included (go/scanner drops them from the literal).
func TestLiteralsCRLF(t *testing.T) {
	src := "package a\r\nvar s = `x\r\ny`\r\n/* a\r\nb */\r\n"
	lits, err := Literals(context.Background(), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, sp := range lits {
		got = append(got, src[sp.From:sp.To])
	}
	if len(got) != 2 || got[0] != "`x\r\ny`" || got[1] != "/* a\r\nb */" {
		t.Fatalf("spans %q", got)
	}
}

// BenchmarkLiterals is the cost the results' grouping pays per byte of a
// Go file (ui/results.go, classFileBytes).
func BenchmarkLiterals(b *testing.B) {
	src, err := os.ReadFile("goscan.go")
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(src)))
	for b.Loop() {
		Literals(context.Background(), src)
	}
}
