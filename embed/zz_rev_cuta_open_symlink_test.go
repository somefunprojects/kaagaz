package embed

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZRevCutARemoteOpenPreservesDotDotAcrossSymlinks(t *testing.T) {
	parent := t.TempDir()
	outside := filepath.Join(parent, "outside")
	remoteRepo := filepath.Join(parent, "repo")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(remoteRepo, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Put a decoy secret.txt at the repo root so lexical "inner/../secret.txt" -> "secret.txt"
	// would wrongly open the decoy instead of failing with wire.ErrOutside.
	if err := os.WriteFile(filepath.Join(remoteRepo, "secret.txt"), []byte("decoy inside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRepo, "sub", "target.txt"), []byte("real sub target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(remoteRepo, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(remoteRepo, "sub", "deep"), filepath.Join(remoteRepo, "inner")); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         remoteRepo,
		WorkspaceID:  "ws-open-symlink-dotdot",
		Machine:      "remote-box",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	virtualRoot := "/remote/host/project"
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: virtualRoot,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(dctx, c2) }()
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

	events := make(chan Event, 16)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     virtualRoot,
		Remote:   client,
		StateDir: t.TempDir(),
		OnEvent: func(ev Event) {
			if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
				events <- ev
			}
		},
	}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ed.CloseDiscard()
		<-ed.Done()
	}()
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}

	t.Run("escaping_symlink_dotdot_rejected", func(t *testing.T) {
		if err := ed.Open("escape/../secret.txt", Lines{From: 1, To: 1}); err != nil {
			// Synchronous rejection is also acceptable if it's ErrOutside.
			if !errors.Is(err, wire.ErrOutside) {
				t.Fatalf("Open(escape/../secret.txt) sync err = %v, want wire.ErrOutside", err)
			}
			return
		}
		select {
		case ev := <-events:
			if ev.Kind != EvOpenFailed {
				t.Fatalf("Open(escape/../secret.txt) emitted %v (Path=%q), want EvOpenFailed with wire.ErrOutside", ev.Kind, ev.Path)
			}
			if !errors.Is(ev.Err, wire.ErrOutside) {
				t.Fatalf("Open(escape/../secret.txt) EvOpenFailed Err = %v, want wire.ErrOutside", ev.Err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timeout waiting for Open(escape/../secret.txt) event")
		}
	})

	t.Run("valid_in_workspace_symlink_dotdot_opens_target", func(t *testing.T) {
		if err := ed.Open("inner/../target.txt", Lines{From: 1, To: 1}); err != nil {
			t.Fatalf("Open(inner/../target.txt) sync err = %v", err)
		}
		select {
		case ev := <-events:
			if ev.Kind != EvOpened {
				t.Fatalf("Open(inner/../target.txt) emitted %v (Err=%v), want EvOpened", ev.Kind, ev.Err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timeout waiting for Open(inner/../target.txt) event")
		}
	})
}
