package goplsclient

// Review finding (hover plumbing r3, lookup/goplsclient, SMALL):
// Client.Hover omits c.checkAlive("") before c.positionToLSP(pos) (unlike
// siblings queryLocations / Definition / References / Implementation and
// Rename). On a closed client, Hover still reads pos.Path from disk and
// returns a file/position error instead of ErrClosed.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
)

func TestZZHover3ClosedClientReturnsErrClosedWithoutReadingDisk(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "gone.go")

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
			if m.Method == "shutdown" {
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": nil})
				return
			}
		}
	})
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, err := c.Definition(context.Background(), Position{Path: missing, Line: 0, Col: 0}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Definition on closed client = %v; want ErrClosed", err)
	}
	if _, err := c.Hover(context.Background(), Position{Path: missing, Line: 0, Col: 0}); !errors.Is(err, ErrClosed) {
		t.Fatalf("SMALL (closed client parity): Client.Hover on closed client returned %v; want ErrClosed (checkAlive before positionToLSP)", err)
	}
}
