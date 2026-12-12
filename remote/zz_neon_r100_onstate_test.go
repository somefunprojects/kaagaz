package remote_test

import (
	"context"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
)

// R100 (review): ClientOptions.OnState is a host callback. When it panics on
// connectLoop, safego catches the first panic and calls linkPanicked, which
// calls emitState(StateGone) unguarded inside safego's onPanic handler.
// Because safego.Catch does not recover a panic inside onPanic, that second
// panic crashes the entire host process.
func TestZZNeonR100OnStatePanicDoesNotCrashHostProcess(t *testing.T) {
	if os.Getenv("ZZ_NEON_R100_ONSTATE_CHILD") == "1" {
		root := t.TempDir()
		srv, err := server.New(server.Options{Root: root, WorkspaceID: "ws-n1", Machine: "m", PollInterval: time.Hour, PingInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		dial, stop := startPipeServer(t, srv)
		defer stop()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var called atomic.Int32
		c, err := remote.NewClient(ctx, remote.ClientOptions{
			Root:         root,
			Dial:         dial,
			PingInterval: -1,
			OnState: func(remote.LinkStatus) {
				called.Add(1)
				panic("host OnState bug")
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		deadline := time.Now().Add(5 * time.Second)
		for called.Load() == 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(150 * time.Millisecond)
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestZZNeonR100OnStatePanicDoesNotCrashHostProcess$", "-test.v")
	cmd.Env = append(os.Environ(), "ZZ_NEON_R100_ONSTATE_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("host process crashed when ClientOptions.OnState panicked: %v\n%s", err, out)
	}
}

// R100 (review): Client.Close calls emitState(StateClosed) unguarded; a panic
// in the host's OnState escapes Close to the host and skips wg.Wait.
func TestZZNeonR100OnStatePanicInCloseDoesNotEscape(t *testing.T) {
	root := t.TempDir()
	srv, err := server.New(server.Options{Root: root, WorkspaceID: "ws-n2", Machine: "m", PollInterval: time.Hour, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	dial, stop := startPipeServer(t, srv)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         dial,
		PingInterval: -1,
		OnState: func(st remote.LinkStatus) {
			if st.State == remote.StateClosed {
				panic("host OnState bug on close")
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic in host OnState escaped remote.Client.Close: %v", r)
		}
	}()
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
