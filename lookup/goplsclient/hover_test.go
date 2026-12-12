package goplsclient

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// Hover asks for plaintext at initialize and reads every shape a server
// may answer: MarkupContent, a string, an array of marked strings, null
// and an empty string ("" each, no error); a 1 MiB doc is cut at HoverCap
// on a rune boundary.
func TestHoverShapesAndCap(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	if err := os.WriteFile(file, []byte("package a\n\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	huge := "x" + strings.Repeat("é", 1<<19) // 1 MiB + 1: HoverCap falls inside a rune
	cases := []struct {
		name   string
		result any
		want   string
	}{
		{"markup", map[string]any{"contents": map[string]any{"kind": "plaintext", "value": "func F()\n\nF does."}}, "func F()\n\nF does."},
		{"string", map[string]any{"contents": "func F()"}, "func F()"},
		{"array", map[string]any{"contents": []any{"func F()", map[string]any{"language": "go", "value": "F does."}}}, "func F()\n\nF does."},
		{"null", nil, ""},
		{"empty", map[string]any{"contents": ""}, ""},
		{"huge", map[string]any{"contents": map[string]any{"kind": "plaintext", "value": huge}}, ""},
	}
	formats := make(chan []string, 1)
	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		in, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		var p struct {
			Capabilities struct {
				TextDocument struct {
					Hover struct{ ContentFormat []string }
				}
			}
		}
		_ = json.Unmarshal(in.Params, &p)
		formats <- p.Capabilities.TextDocument.Hover.ContentFormat
		_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": in.ID, "result": map[string]any{}})
		for i := 0; ; {
			m, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			if m.Method != "textDocument/hover" {
				continue
			}
			_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": cases[i].result})
			i++
		}
	})
	if f := <-formats; len(f) != 1 || f[0] != "plaintext" {
		t.Fatalf("hover contentFormat %q, want [plaintext]", f)
	}
	for _, tc := range cases {
		got, err := c.Hover(context.Background(), Position{Path: file, Line: 2, Col: 5})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if tc.name == "huge" {
			if len(got) > HoverCap || len(got) < HoverCap-utf8.UTFMax || !utf8.ValidString(got) || !strings.HasPrefix(huge, got) {
				t.Fatalf("huge: %d bytes, valid %v; want a prefix of at most %d bytes cut on a rune", len(got), utf8.ValidString(got), HoverCap)
			}
			continue
		}
		if got != tc.want {
			t.Fatalf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
