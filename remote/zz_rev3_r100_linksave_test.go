package remote_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// rev3PanicConn panics on the link's reader goroutine once armed: the
// next Read that returns data (the answer to the save in flight) panics.
type rev3PanicConn struct {
	io.ReadWriteCloser
	armed *atomic.Bool
}

func (c rev3PanicConn) Read(p []byte) (int, error) {
	n, err := c.ReadWriteCloser.Read(p)
	if n > 0 && c.armed.CompareAndSwap(true, false) {
		panic("rev3: link reader bug with a save in flight")
	}
	return n, err
}

// R100 (rev3): a panic on the link's goroutines while a save is in flight
// is that link's lost connection: the save in flight ends at once with an
// error that names the reason (never hangs, never reports saved), the
// link is gone with the reason, and a later save is refused with it.
func TestRev3R100LinkPanicDuringSave(t *testing.T) {
	root := t.TempDir()
	srv, err := server.New(server.Options{Root: root, WorkspaceID: "ws-r3", Machine: "m", PollInterval: time.Hour, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	dial, stop := startPipeServer(t, srv)
	defer stop()
	var armed atomic.Bool
	pdial := func(ctx context.Context) (io.ReadWriteCloser, error) {
		rw, err := dial(ctx)
		if err != nil {
			return nil, err
		}
		return rev3PanicConn{rw, &armed}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, err := remote.NewClient(ctx, remote.ClientOptions{Root: root, Dial: pdial, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "s.txt")
	if err := os.WriteFile(p, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, id, err := a.Store().Read(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	e, _ := id.Expect()
	time.Sleep(50 * time.Millisecond)

	data := []byte("the person's text\n")
	armed.Store(true)
	type res struct{ err error }
	done := make(chan res, 1)
	go func() {
		_, err := a.Store().Replace(ctx, p, e, sha256.Sum256(data), data, filestore.Options{})
		done <- res{err}
	}()
	var saveErr error
	select {
	case r := <-done:
		saveErr = r.err
	case <-time.After(5 * time.Second):
		t.Fatal("a save in flight when its link panicked never ended")
	}
	if armed.Load() {
		t.Fatal("setup: the link's reader never panicked")
	}
	if saveErr == nil {
		t.Fatal("a save whose answer was lost to the link's panic reported saved")
	}
	if !strings.Contains(saveErr.Error(), "internal error") {
		t.Errorf("the save in flight when the link panicked: %v, want an error naming the reason (the link stopped on an internal error)", saveErr)
	}
	deadline := time.Now().Add(5 * time.Second)
	for a.Status().State != remote.StateGone && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st := a.Status(); st.State != remote.StateGone {
		t.Fatalf("link after the panic: %v (%v), want gone", st.State, st.Err)
	}
	_, err = a.Store().Replace(ctx, p, e, sha256.Sum256(data), data, filestore.Options{})
	if err == nil || !errors.Is(err, remote.ErrGone) || !strings.Contains(err.Error(), "internal error") {
		t.Errorf("a later save: %v, want refused with the reason", err)
	}
}
