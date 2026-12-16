package remote_test

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

type zzRevPanicClock struct{}

func (zzRevPanicClock) WallNow() time.Time     { return time.Now() }
func (zzRevPanicClock) MonoNow() time.Duration { return 0 }
func (zzRevPanicClock) NewTimer(time.Duration) wire.PeerTimer {
	panic("zz_rev_panic_done: connectLoop clock panic")
}

// Finding (SMALL): remote.NewClient (remote/remote.go:300-307) still defers
// c.wg.Done() inside connectLoop's safego.Go body instead of using
// safego.GoDone(&c.wg, ...). When connectLoop panics, c.wg.Done() runs before
// c.linkPanicked calls ClientOptions.OnPanic, so Client.Close() (c.wg.Wait())
// can return while OnPanic is still running.
func TestZZRevPanicDoneCloseWaitsForConnectLoopPanicReport(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	entered, ended := make(chan struct{}), make(chan struct{})
	var enterOnce sync.Once
	var closed, late atomic.Bool

	c, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         "/work/repo",
		Dial:         func(context.Context) (io.ReadWriteCloser, error) { return nil, errors.New("dial refused") },
		Clock:        zzRevPanicClock{},
		PingInterval: -1,
		OnPanic: func(string, any, []byte) {
			enterOnce.Do(func() {
				close(entered)
				time.Sleep(200 * time.Millisecond)
				late.Store(closed.Load())
				close(ended)
			})
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: connectLoop panic was not reported to OnPanic")
	}

	_ = c.Close()
	closed.Store(true)

	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("OnPanic never ended")
	}
	if late.Load() {
		t.Fatal("remote.Client.Close returned before ClientOptions.OnPanic finished")
	}
}
