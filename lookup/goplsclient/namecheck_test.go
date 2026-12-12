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

func TestIdentAt(t *testing.T) {
	line := "var X = Greet(😀ä_1)"
	for _, tc := range []struct {
		col  int
		want string
	}{
		{8, "Greet"}, {10, "Greet"}, {13, "Greet"}, // start, middle, just after
		{14, ""}, {7, ""}, // on the emoji after "(", on the space after "="
		{18, "ä_1"}, {99, ""},
	} {
		if got := identAt(line, tc.col); got != tc.want {
			t.Errorf("identAt(%q, %d) = %q, want %q", line, tc.col, got, tc.want)
		}
	}
}

// A file nobody reported converts when the range spells the queried identifier, stays
// unconverted when it does not or when the caret is not on an identifier, and a result whose
// URI is not a local file is dropped.
func TestNameCheckedDiskColumns(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	if err := os.WriteFile(a, []byte("package a\n😀 Greet() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("package a\nvar X = Greet()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	aURI, _ := PathToURI(a)
	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		for {
			m, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			switch m.Method {
			case "initialize", "shutdown":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
			case "textDocument/definition":
				loc := func(s, e int) map[string]any {
					return map[string]any{"uri": aURI, "range": map[string]any{
						"start": map[string]any{"line": 1, "character": s}, "end": map[string]any{"line": 1, "character": e}}}
				}
				bad := loc(3, 8)
				bad["uri"] = "untitled:Untitled-1"
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": []any{loc(3, 8), bad, loc(5, 10)}})
			case "exit":
				return
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	locs, err := c.Definition(ctx, Position{Path: b, Line: 1, Col: 13}) // just after Greet
	if err != nil || len(locs) != 2 {
		t.Fatalf("want 2 locations (non-file URI dropped), got %+v %v", locs, err)
	}
	if l := locs[0]; l.ColumnsUnconverted || l.Col != 5 || l.EndCol != 10 {
		t.Errorf("range spelling Greet: want converted 5..10, got %+v", l)
	}
	if l := locs[1]; !l.ColumnsUnconverted || l.Col != 5 || l.EndCol != 10 {
		t.Errorf("range not spelling Greet: want unconverted UTF-16 5..10, got %+v", l)
	}
	locs, err = c.Definition(ctx, Position{Path: b, Line: 1, Col: 6}) // on "="
	if err != nil || len(locs) != 2 || !locs[0].ColumnsUnconverted {
		t.Fatalf("caret not on an identifier: want unconverted, got %+v %v", locs, err)
	}
}
