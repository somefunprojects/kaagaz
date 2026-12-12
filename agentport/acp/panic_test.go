package acp

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

// A panic in a callback on the reading goroutine ends the connection as a
// close would: every pending call is answered "closed" with the panic as
// its fault, onClose runs, the stream is ended, and the process lives.
func TestReaderPanicEndsTheConnectionNotTheProcess(t *testing.T) {
	inR, inW := io.Pipe()
	c := newConn(io.Discard)
	stopped := make(chan struct{})
	c.stop = func() { close(stopped); inR.Close() }
	c.onNotify = func(string, json.RawMessage) { panic("boom in a callback") }
	c.onRequest = func(json.RawMessage, string, json.RawMessage) {}
	closed := make(chan struct{})
	c.onClose = func() { close(closed) }
	got := make(chan reply, 1)
	if _, err := c.start("x", struct{}{}, func(r reply) { got <- r }); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); c.read(inR) }()
	go inW.Write([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{}}` + "\n"))

	select {
	case r := <-got:
		if !r.closed || r.fault == nil || !strings.Contains(r.fault.Error(), "boom in a callback") {
			t.Fatalf("pending call answered %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the pending call was never answered")
	}
	for _, ch := range []chan struct{}{stopped, closed, done} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("the reader did not end the stream, call onClose and return")
		}
	}
	if c.panics != 1 {
		t.Fatalf("panics = %d", c.panics)
	}
}
