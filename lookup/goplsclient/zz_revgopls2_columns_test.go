package goplsclient

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Reviewer rev-gopls2 (fix-gopls 2bc5e0d, R64a). The promise: a Location is either
// ColumnsUnconverted or its byte columns are exactly where gopls's answer is, and for a file
// not open the converted range spells the expected identifier.

// rg2Fake answers initialize/shutdown and, for each query method, the JSON result result
// returns (nil means null).
func rg2Fake(t *testing.T, folders []string, result func(method string) any) *Client {
	t.Helper()
	return startMockPipeClient(t, folders, func(r *bufio.Reader, w io.Writer) {
		for {
			m, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			switch m.Method {
			case "initialize", "shutdown":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
			case "textDocument/definition", "textDocument/references", "workspace/symbol":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result(m.Method)})
			case "exit":
				return
			}
		}
	})
}

func rg2Loc(t *testing.T, path string, line, start, end int) map[string]any {
	t.Helper()
	uri, err := PathToURI(path)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"uri": uri, "range": map[string]any{
		"start": map[string]any{"line": line, "character": start},
		"end":   map[string]any{"line": line, "character": end},
	}}
}

func rg2Write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rg2Ctx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// BIG (wrong columns trusted: the name check compares a substring, not an identifier). gopls
// read b.go when the reference to foo was at UTF-16 8..11 of line 1. b.go has since changed on
// disk so that line 1 holds a longer identifier there (foo2, xfoo, fooé, foo𝑥). The converted
// range spells "foo" but is part of another identifier, and the client reports it as trusted.
// Expected: a range is trusted only when it is the whole identifier (no identifier rune just
// before or after it), else ColumnsUnconverted.
func TestZZRevGopls2NameCheckAcceptsPartOfLongerIdentifier(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		start      int // UTF-16 start of "foo" in what gopls read
	}{
		{"suffix digit", "var _ = foo2", 8},
		{"prefix letter", "var _ = xfoo", 9},
		{"suffix unicode letter", "var _ = fooé", 8},
		{"suffix non-BMP letter", "var _ = foo𝑥", 8},
		{"prefix underscore", "var _ = _foo", 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			q, b := filepath.Join(dir, "q.go"), filepath.Join(dir, "b.go")
			rg2Write(t, q, "package a\nvar _ = foo\n")
			rg2Write(t, b, "package a\n"+tc.line+"\n")
			c := rg2Fake(t, []string{dir}, func(string) any {
				return []any{rg2Loc(t, b, 1, tc.start, tc.start+3)}
			})
			locs, err := c.References(rg2Ctx(t), Position{Path: q, Line: 1, Col: 8}, true)
			if err != nil || len(locs) != 1 {
				t.Fatalf("References: %+v %v", locs, err)
			}
			l := locs[0]
			if !l.ColumnsUnconverted {
				t.Fatalf("b.go line %q: range %d..%d spells foo only as part of a longer identifier, yet it is trusted (%+v)",
					tc.line, l.Col, l.EndCol, l)
			}
		})
	}
}

// BIG (answer to another identifier trusted; DECISIONS says such results "fail the name
// check", but open-buffer results are never checked). q.go is not open and changed on disk
// after gopls read it: the caret is on foo now, but at that UTF-16 column gopls's copy has bar,
// so gopls answers for bar. Its result in the open buffer o.go spells bar and comes back
// trusted as a reference to foo. Expected: when the query position was converted against text
// gopls may not hold (a file not open), a result that does not spell the queried identifier
// is not trusted, wherever it is.
func TestZZRevGopls2DiskQueryAnswerForOtherIdentInOpenBufferTrusted(t *testing.T) {
	dir := t.TempDir()
	q, o := filepath.Join(dir, "q.go"), filepath.Join(dir, "o.go")
	rg2Write(t, q, "package a\nvar _ = foo + bar\n") // gopls read "var _ = bar + foo"
	oText := "package a\nfunc f() { _ = bar }\n"
	rg2Write(t, o, oText)
	c := rg2Fake(t, []string{dir}, func(string) any {
		return []any{rg2Loc(t, o, 1, 15, 18)} // bar in o.go
	})
	if err := c.DidOpen(rg2Ctx(t), o, 1, oText); err != nil {
		t.Fatal(err)
	}
	locs, err := c.References(rg2Ctx(t), Position{Path: q, Line: 1, Col: 8}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range locs {
		if l.ColumnsUnconverted {
			continue
		}
		line, _ := lineAt(oText, l.Line)
		if got := line[l.Col:l.EndCol]; got != "foo" {
			t.Fatalf("References of foo returned a trusted location spelling %q in open buffer o.go (%+v)", got, l)
		}
	}
}

// BIG (invented columns trusted). A result without a range (a WorkspaceSymbol location with
// only a uri, or a Location/LocationLink missing its range) comes back as line 0 col 0..0 with
// ColumnsUnconverted false: a made-up position reported as exact. Expected: dropped, or
// ColumnsUnconverted.
func TestZZRevGopls2ResultWithoutRangeTrustedAtZero(t *testing.T) {
	dir := t.TempDir()
	q, o := filepath.Join(dir, "q.go"), filepath.Join(dir, "o.go")
	rg2Write(t, q, "package a\nvar _ = foo\n")
	oText := "package a\n\nvar foo int\n"
	rg2Write(t, o, oText)
	oURI, err := PathToURI(o)
	if err != nil {
		t.Fatal(err)
	}
	c := rg2Fake(t, []string{dir}, func(method string) any {
		if method == "workspace/symbol" {
			return []any{map[string]any{"name": "foo", "kind": 13, "location": map[string]any{"uri": oURI}}}
		}
		return []any{map[string]any{"uri": oURI}}
	})
	if err := c.DidOpen(rg2Ctx(t), o, 1, oText); err != nil {
		t.Fatal(err)
	}
	locs, err := c.Definition(rg2Ctx(t), Position{Path: q, Line: 1, Col: 8})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range locs {
		if !l.ColumnsUnconverted {
			t.Errorf("definition result with no range reported as exact columns %+v", l)
		}
	}
}
