package embed

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG 6: Editor.SetLookupMode spawns an independent goroutine per call
// without serializing them, so rapid SetLookupMode(LookupIndex) followed by
// SetLookupMode(LookupOff) can apply out of order and leave the remote server
// stuck in LookupIndex.
func TestRevP4EmbedSetLookupModeOrdering(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var mu sync.Mutex
	var lastMode string
	var inflight sync.WaitGroup
	sawOff := make(chan struct{})
	var offOnce sync.Once

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/embed-order",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() {
				p, err := wire.NewPeer(ctx, c2, wire.PeerHandlerFunc(func(_ context.Context, req *wire.Request) (any, error) {
					if req.Op != remote.OpLookupSetMode {
						return nil, wire.Errorf(wire.CodeUnsupported, "unsupported %s", req.Op)
					}
					inflight.Add(1)
					defer inflight.Done()
					var r remote.LookupModeReq
					if err := req.Decode(&r); err != nil {
						return nil, err
					}
					if r.Mode == remote.LookupModeIndex {
						// Delay briefly; if "off" runs concurrently, "off"
						// finishes first and "index" overwrites it.
						select {
						case <-sawOff:
							time.Sleep(15 * time.Millisecond)
						case <-time.After(100 * time.Millisecond):
						}
					} else if r.Mode == remote.LookupModeOff {
						offOnce.Do(func() { close(sawOff) })
					}
					mu.Lock()
					lastMode = r.Mode
					mu.Unlock()
					return remote.LookupStatusResp{Status: "off"}, nil
				}), wire.PeerOptions{
					Peer:         "order-test-server",
					PingInterval: -1,
				})
				if err != nil {
					_ = c2.Close()
					return
				}
				<-p.Done()
			}()
			return c1, nil
		},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:   "/remote/embed-order",
		Remote: client,
	}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeOK(t, ed)
		<-ed.Done()
	}()

	ed.SetLookupMode(LookupIndex)
	ed.SetLookupMode(LookupOff)

	select {
	case <-sawOff:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SetLookupMode(LookupOff)")
	}
	// Let any concurrent in-flight SetLookupMode("index") finish as well.
	time.Sleep(40 * time.Millisecond)
	inflight.Wait()

	mu.Lock()
	got := lastMode
	mu.Unlock()
	if got != remote.LookupModeOff {
		t.Fatalf("final remote lookup mode = %q, want %q (SetLookupMode calls applied out of order)", got, remote.LookupModeOff)
	}
}
