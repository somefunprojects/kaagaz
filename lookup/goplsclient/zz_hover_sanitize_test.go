package goplsclient

// Review findings in goplsclient.Hover:
//  1. Untrusted doc comments returned by gopls are not passed through
//     display.Safe (unlike client.go:830 which uses display.SafeLine on
//     $/progress): ANSI escapes, BiDi overrides and NUL reach piece 2 raw.
//  2. Unlike queryLocations, Hover does not check ctx.Err() before calling
//     positionToLSP, so an already-cancelled hover still reads the file from
//     disk (and returns a read error on a missing file instead of ctx.Err()).

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/display"
)

func TestZZHoverSanitizesControlChars(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	if err := os.WriteFile(file, []byte("package a\n\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unsafeDoc := "func F()\n\n\x1b[31mred\x1b[0m \u202ereversed\x00"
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
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{
					"contents": map[string]any{"kind": "plaintext", "value": unsafeDoc},
				}})
			}
		}
	})

	got, err := c.Hover(context.Background(), Position{Path: file, Line: 2, Col: 5})
	if err != nil {
		t.Fatal(err)
	}
	if got != display.Safe(got) || strings.ContainsAny(got, "\x1b\x00") || strings.ContainsRune(got, '\u202e') {
		t.Fatalf("SMALL (sanitize): Hover returned raw unsafe control/BiDi characters: %q (want display.Safe)", got)
	}
}

func TestZZHoverCancelledSkipsDiskRead(t *testing.T) {
	dir := t.TempDir()
	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		in, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": in.ID, "result": map[string]any{}})
		for {
			if _, ok := readMockMsg(t, r); !ok {
				return
			}
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Hover(ctx, Position{Path: filepath.Join(dir, "missing.go"), Line: 0, Col: 0})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("SMALL (cancel): Hover on already-cancelled ctx read disk first and returned %v; want context.Canceled", err)
	}
}
