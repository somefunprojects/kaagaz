package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// Promise B: exit 3 means exactly "no editor". An editor that is found and
// answers HELLO, but speaks another protocol version (an old editor still
// running after kgz was upgraded), is an editor: a host that reads exit 3 as
// "start one" would start a second editor on the same socket.
func TestZZHngVersionMismatchIsNotNoEditor(t *testing.T) {
	dir, err := os.MkdirTemp("", "hng")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := sock.Listen(filepath.Join(dir, "e.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		wire.ServeListener(ctx, ln, &lookupEditor{Hub: wire.NewHub(nil)}, wire.Options{Peer: "editor-from-the-future", MinVersion: 999, MaxVersion: 999})
		close(done)
	}()
	defer func() { cancel(); <-done }()

	code, _, errs := runDt(map[string]string{sock.EnvSocket: ln.Addr()}, dir, "open", "a.go")
	if !strings.Contains(errs, "protocol version mismatch") {
		t.Fatalf("expected the version refusal, got exit %d: %q", code, errs)
	}
	if code == exitNoInstance {
		t.Fatalf("an editor that answered HELLO with another protocol version exits %d (exitNoInstance, \"no editor\"): %q", code, errs)
	}
}
