package goplsclient

import (
	"bufio"
	"io"
	"testing"
	"time"
)

// Attack (gopls-keep): if gopls sends $/progress begin and crashes/exits
// without sending end, Client.Working() must clear to nil once the client is
// done instead of reporting stale progress forever.
func TestZZGK_ProgressClearedOnCrashWithoutEnd(t *testing.T) {
	crash := make(chan struct{})
	c := startMockPipeClient(t, nil, func(r *bufio.Reader, w io.Writer) {
		init, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": init.ID, "result": map[string]any{"capabilities": map[string]any{}}})
		if _, ok := readMockMsg(t, r); !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{
			"jsonrpc": "2.0",
			"method":  "$/progress",
			"params":  map[string]any{"token": 1, "value": map[string]any{"kind": "begin", "title": "Setting up workspace", "message": "Loading packages..."}},
		})
		<-crash
		// Exit without sending $/progress end (simulating mid-load crash).
	})
	for end := time.Now().Add(2 * time.Second); c.Working() == nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("begin never observed")
		}
	}
	close(crash)
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		t.Fatal("client did not finish after server crash")
	}
	if w := c.Working(); w != nil {
		t.Fatalf("Working() after crash without end = %+v, want nil", w)
	}
}

// Attack (gopls-keep): a $/progress begin arriving right before/during Close
// must not leave Client.Working() non-nil after Close returns.
func TestZZGK_ProgressAfterCloseCleared(t *testing.T) {
	c := startMockPipeClient(t, nil, func(r *bufio.Reader, w io.Writer) {
		init, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": init.ID, "result": map[string]any{"capabilities": map[string]any{}}})
		if _, ok := readMockMsg(t, r); !ok {
			return
		}
		for {
			msg, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			if msg.Method == "shutdown" {
				_ = writeMockFrame(w, map[string]any{
					"jsonrpc": "2.0",
					"method":  "$/progress",
					"params":  map[string]any{"token": "late", "value": map[string]any{"kind": "begin", "title": "Late work"}},
				})
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": nil})
				return
			}
		}
	})
	_ = c.Close()
	if w := c.Working(); w != nil {
		t.Fatalf("Working() after Close = %+v, want nil", w)
	}
}

// Attack (gopls-keep): a $/progress begin with empty title/message (or only
// dots) must not store a non-nil Work with empty What (which causes
// Handle.Doing to return "" instead of falling back to "type-checking").
func TestZZGK_ProgressEmptyBeginIgnored(t *testing.T) {
	step := make(chan map[string]any)
	c := startMockPipeClient(t, nil, func(r *bufio.Reader, w io.Writer) {
		init, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": init.ID, "result": map[string]any{"capabilities": map[string]any{}}})
		if _, ok := readMockMsg(t, r); !ok {
			return
		}
		for p := range step {
			_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "method": "$/progress", "params": p})
		}
		for {
			if _, ok := readMockMsg(t, r); !ok {
				return
			}
		}
	})
	defer close(step)
	step <- map[string]any{"token": "empty", "value": map[string]any{"kind": "begin", "title": "...", "message": ""}}
	time.Sleep(50 * time.Millisecond)
	if w := c.Working(); w != nil && w.What == "" {
		t.Fatalf("empty $/progress begin stored non-nil Work with empty What: %+v", w)
	}
}
