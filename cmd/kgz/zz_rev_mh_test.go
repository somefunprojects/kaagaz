package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire/sock"
)

// rev-mh (SMALL): an embedded editor before its first Open listens but
// accepts nothing, so every dt (Discover's live probe, then the dial)
// leaves its connections in the socket's backlog. An agent polling dt
// until the editor is ready fills that backlog (kern.ipc.somaxconn, 128 on
// macOS) after some dozens of tries; from then on dt says the editor is
// gone ("was the editor window closed?"), which is false: it is there and
// not ready.
func TestZZRevMHNotReadyBacklogSaysClosed(t *testing.T) {
	dir, err := os.MkdirTemp("", "dtmh")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := sock.Listen(filepath.Join(dir, "e.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// what earlier dt runs left behind (each closed its end; none accepted)
	for i := 0; i < 400; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		c, err := sock.Dial(ctx, ln.Addr())
		cancel()
		if err != nil {
			t.Logf("backlog full after %d connections: %v", i, err)
			break
		}
		c.Close() // as dt does when it gives up
	}
	old := handshakeWait
	handshakeWait = 200 * time.Millisecond
	defer func() { handshakeWait = old }()
	code, _, errs := runDt(map[string]string{sock.EnvSocket: ln.Addr()}, dir, "open", "a.go")
	if !strings.Contains(errs, "not ready") {
		t.Fatalf("exit %d: a live editor that is not ready yet is reported as:\n%s", code, errs)
	}
}
