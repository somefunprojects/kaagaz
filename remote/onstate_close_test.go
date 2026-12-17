package remote_test

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

// The rule on ClientOptions.OnState and Client.AddStateListener (front's
// ruling): a state callback may run on a goroutine Close waits for, so it
// must not call Close; to close on a state, close from a goroutine of your
// own (go c.Close()). These tests hold the documented way: it returns, on
// the two paths that tell StateGone on the connect loop's own goroutine (a
// Dialer's ErrGone, and a panic in the loop through linkPanicked).

// onstateCloseHangGuard is a hang guard, not a budget: Close returns in
// milliseconds once the loop's goroutine has ended.
const onstateCloseHangGuard = 10 * time.Second

// closeOnGone returns a state callback that, on the first StateGone,
// closes the client it receives on cc from a goroutine of its own, and a
// channel closed when that Close has returned.
func closeOnGone(cc <-chan *remote.Client) (func(remote.LinkStatus), <-chan struct{}) {
	returned := make(chan struct{})
	var once sync.Once
	return func(st remote.LinkStatus) {
		if st.State != remote.StateGone {
			return
		}
		once.Do(func() {
			go func() {
				_ = (<-cc).Close()
				close(returned)
			}()
		})
	}, returned
}

func waitCloseReturned(t *testing.T, returned <-chan struct{}) {
	t.Helper()
	select {
	case <-returned:
	case <-time.After(onstateCloseHangGuard):
		t.Fatal("Close started from the state callback's own goroutine on StateGone never returned")
	}
}

// onstatePanicClock panics in the connect loop's backoff (sleepBackoff's
// NewTimer), so the loop itself panics and linkPanicked tells StateGone on
// the loop's goroutine, before Close's wait on it can end.
type onstatePanicClock struct{}

func (onstatePanicClock) WallNow() time.Time     { return time.Now() }
func (onstatePanicClock) MonoNow() time.Duration { return 0 }
func (onstatePanicClock) NewTimer(time.Duration) wire.PeerTimer {
	panic("onstate_close: connect loop panic")
}

func TestOnStateGoCloseOnGoneReturnsDialerErrGone(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*onstateCloseHangGuard)
	defer cancel()
	cc := make(chan *remote.Client, 1)
	onState, returned := closeOnGone(cc)
	c, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         "/work/gone",
		Dial:         func(context.Context) (io.ReadWriteCloser, error) { return nil, remote.ErrGone },
		PingInterval: -1,
		OnState:      onState,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	cc <- c
	waitCloseReturned(t, returned)
	if st := c.Status().State; st != remote.StateClosed && st != remote.StateGone {
		t.Fatalf("state after Close: %v", st)
	}
}

func TestOnStateGoCloseOnGoneReturnsLoopPanic(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*onstateCloseHangGuard)
	defer cancel()
	cc := make(chan *remote.Client, 1)
	onState, returned := closeOnGone(cc)
	c, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         "/work/panic",
		Dial:         func(context.Context) (io.ReadWriteCloser, error) { return nil, errors.New("dial refused") },
		Clock:        onstatePanicClock{},
		PingInterval: -1,
		OnState:      onState,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	cc <- c
	waitCloseReturned(t, returned)
}

func TestStateListenerGoCloseOnGoneReturns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*onstateCloseHangGuard)
	defer cancel()
	release := make(chan struct{})
	c, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/work/gone",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			<-release // the listener is registered before the loop can tell StateGone
			return nil, remote.ErrGone
		},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	cc := make(chan *remote.Client, 1)
	cc <- c
	listener, returned := closeOnGone(cc)
	defer c.AddStateListener(listener)()
	close(release)
	waitCloseReturned(t, returned)
}
