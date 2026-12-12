package goplsclient

// Review finding (hover plumbing r2, lookup/goplsclient, P5):
// Every other Client RPC method (Definition, References, Implementation,
// call, notify, Shutdown) normalizes a nil ctx to context.Background().
// Client.Hover calls ctx.Err() directly and panics on a nil ctx.

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestZZHover2NilCtxPanics(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	if err := os.WriteFile(file, []byte("package a\n\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		in, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": in.ID, "result": map[string]any{}})
		for {
			m, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			if m.Method == "textDocument/hover" {
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": json.RawMessage(`{"contents":{"kind":"plaintext","value":"func F()"}}`)})
			}
		}
	})
	var panicked any
	var got string
	var err error
	func() {
		defer func() { panicked = recover() }()
		//nolint:staticcheck // intentionally testing nil context parity with sibling Client methods
		got, err = c.Hover(nil, Position{Path: file, Line: 2, Col: 5})
	}()
	if panicked != nil {
		t.Fatalf("SMALL (P5 panic): Client.Hover(nil, pos) panicked: %v", panicked)
	}
	if err != nil || got != "func F()" {
		t.Fatalf("Hover(nil) = %q, %v; want %q, nil", got, err, "func F()")
	}
}
