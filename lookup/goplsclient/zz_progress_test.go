package goplsclient

import (
	"bufio"
	"io"
	"testing"
	"time"
)

// gopls-keep (c): $/progress begin is kept, in editor speak and made safe
// to show, until its own end; another token's end leaves it.
func TestProgressWorking(t *testing.T) {
	step := make(chan []map[string]any)
	c := startMockPipeClient(t, nil, func(r *bufio.Reader, w io.Writer) {
		init, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": init.ID, "result": map[string]any{"capabilities": map[string]any{}}})
		if _, ok := readMockMsg(t, r); !ok { // initialized
			return
		}
		for vs := range step {
			for _, v := range vs {
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "method": "$/progress", "params": v})
			}
		}
		for { // until the client closes
			if _, ok := readMockMsg(t, r); !ok {
				return
			}
		}
	})
	defer close(step)
	until := func(what string, ok func(*Work) bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if ok(c.Working()) {
				return
			}
		}
		t.Fatalf("not in 5 s: %s (have %+v)", what, c.Working())
	}
	begin := func(tok any, title, msg string) map[string]any {
		return map[string]any{"token": tok, "value": map[string]any{"kind": "begin", "title": title, "message": msg}}
	}
	end := func(tok any) map[string]any {
		return map[string]any{"token": tok, "value": map[string]any{"kind": "end", "message": "Finished loading packages."}}
	}
	if c.Working() != nil {
		t.Fatal("work before any progress")
	}
	step <- []map[string]any{begin(1, "Setting up workspace", "Loading packages...")}
	until("loading packages", func(w *Work) bool { return w != nil && w.What == "loading packages" && !w.Since.IsZero() })
	step <- []map[string]any{begin("b", "Indexing\x1b[2J", ""), end(1)}
	until("the second begin, escaped, kept past the first's end", func(w *Work) bool { return w != nil && w.What == `indexing\x1b[2j` })
	step <- []map[string]any{end("b")}
	until("none after its end", func(w *Work) bool { return w == nil })
}
