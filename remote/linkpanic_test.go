package remote_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// R100 (front's ruling): a remote link has one owner. A panic on one of
// its goroutines ends that link as a lost connection that does not come
// back would: StateGone with the reason, saves refused with it. Another
// link to the same workspace (another editor) goes on saving. The process
// goes on.
func TestLinkPanicIsLostConnectionForThatLinkOnly(t *testing.T) {
	loadbudget.Watch(t)
	root := t.TempDir()
	srv, err := server.New(server.Options{Root: root, WorkspaceID: "ws-p", Machine: "m", PollInterval: 20 * time.Millisecond, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	dial, stop := startPipeServer(t, srv)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var told atomic.Int32
	a, err := remote.NewClient(ctx, remote.ClientOptions{Root: root, Dial: dial, PingInterval: -1,
		OnPanic: func(string, any, []byte) { told.Add(1) }})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := remote.NewClient(ctx, remote.ClientOptions{Root: root, Dial: dial, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := a.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(root, "w.txt")
	if err := os.WriteFile(p, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// a's watch callback panics on the link's fs.note goroutine.
	if _, err := a.Store().Watch(p, func(filestore.Identity) { panic("link goroutine bug") }); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := os.WriteFile(p, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for a.Status().State != remote.StateGone && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st := a.Status(); st.State != remote.StateGone || st.Err == nil || !strings.Contains(st.Err.Error(), "internal error") {
		t.Fatalf("a's link after the panic: %v (%v), want gone with the reason", st.State, st.Err)
	}
	if told.Load() != 1 {
		t.Errorf("ClientOptions.OnPanic told %d times, want once", told.Load())
	}

	// a's save is refused with the reason, at once.
	data := []byte("mine\n")
	start := time.Now()
	_, err = a.Store().Replace(ctx, p, filestore.Expect{Absent: true}, sha256.Sum256(data), data, filestore.Options{})
	if err == nil || !errors.Is(err, remote.ErrGone) || !strings.Contains(err.Error(), "internal error") {
		t.Errorf("a's save after its link panicked: %v, want refused with the reason", err)
	}
	if time.Since(start) > loadbudget.Budget(2*time.Second) {
		t.Errorf("a's save took %v: it waited on a dead link", time.Since(start))
	}

	// b, the other editor's link, saves.
	cur, id, err := b.Store().Read(ctx, p)
	if err != nil {
		t.Fatalf("b's read: %v", err)
	}
	e, _ := id.Expect()
	next := append(cur, "b's line\n"...)
	if _, err := b.Store().Replace(ctx, p, e, sha256.Sum256(next), next, filestore.Options{}); err != nil {
		t.Fatalf("b's save after a's link panicked: %v", err)
	}
	if st := b.Status(); st.State != remote.StateConnected {
		t.Fatalf("b's link: %v, want connected", st.State)
	}
}
