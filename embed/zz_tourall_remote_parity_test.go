package embed

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// Remote vs local parity: remote/server dtBridge.normalizeRef rewrites outside
// stops (symlink escape or "..") to "/", so remote refusals name "/:1" instead
// of the stop path in both CheckTour and checkExcerptsNamed, and kgz-style
// absolute paths diverge between remote (normalized before CheckTour) and local
// (unnormalized in CheckTour).
func TestZZTourAllRemoteOutsideStopParity(t *testing.T) {
	parent := t.TempDir()
	outside := filepath.Join(parent, "outside")
	remoteRoot := filepath.Join(parent, "repo")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(remoteRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	var lines strings.Builder
	for i := 1; i <= 15; i++ {
		lines.WriteString("line\n")
	}
	if err := os.WriteFile(filepath.Join(remoteRoot, "a.go"), []byte(lines.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(remoteRoot, "escape.go")); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         remoteRoot,
		WorkspaceID:  "ws-remote-parity",
		Machine:      "remote-box",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dtL := inproc.Listen("remote-tour-parity-dt")
	defer dtL.Close()
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()

	virtualRoot := "/remote/host/repo"
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: virtualRoot,
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(ctx, c2) }()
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

	opened := make(chan Event, 4)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     virtualRoot,
		Remote:   client,
		StateDir: t.TempDir(),
		OnEvent: func(ev Event) {
			if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
				opened <- ev
			}
		},
	}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeOK(t, ed)
		<-ed.Done()
	}()
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-opened:
		if ev.Kind != EvOpened {
			t.Fatalf("expected EvOpened, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvOpened")
	}

	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dtClient, err := wire.NewClient(ctx, rw, wire.Options{
		Peer:      "dt-remote-parity",
		Workspace: wire.Workspace{ID: "ws-remote-parity"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dtClient.Close()

	localEd := newRig(t, Options{Root: remoteRoot})
	localL := inproc.Listen("local-tour-parity")
	if err := localEd.ed.Serve(ctx, localL, ServeOptions{Workspace: "ws-local-parity", Lookups: LookupIndex}); err != nil {
		t.Fatal(err)
	}
	localEd.open("a.go", Lines{From: 1, To: 1})
	localClient, err := dial(t, localL, "ws-local-parity", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	defer localClient.Close()

	stop := func(text, path string, from, to int) wire.TourPart {
		return wire.TourPart{Text: text, Stop: &wire.Ref{Path: path, Lines: &wire.LineRange{From: from, To: to}}}
	}

	t.Run("outside_symlink_stop_names_stop_not_slash", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour:  []wire.TourPart{stop("ok", "a.go", 1, 2), stop("escape", "escape.go", 1, 1)},
		}
		_, rerr := dtClient.Show(ctx, req)
		_, lerr := localClient.Show(ctx, req)
		if !errors.Is(rerr, wire.ErrOutside) || !errors.Is(lerr, wire.ErrOutside) {
			t.Fatalf("expected ErrOutside: remote=%v local=%v", rerr, lerr)
		}
		if !strings.Contains(rerr.Error(), "escape.go:1") || strings.Contains(rerr.Error(), "/:1") {
			t.Fatalf("remote refusal replaced stop path with '/':\nremote:\n%s\nlocal:\n%s", rerr, lerr)
		}
	})

	t.Run("outside_plus_limit_names_stop_not_slash", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour:  []wire.TourPart{stop("escape", "escape.go", 1, 500)},
		}
		_, rerr := dtClient.Show(ctx, req)
		_, lerr := localClient.Show(ctx, req)
		if !errors.Is(rerr, wire.ErrBadRequest) || !errors.Is(lerr, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest: remote=%v local=%v", rerr, lerr)
		}
		if !strings.Contains(rerr.Error(), "stop 1 (escape.go:1-500)") || !strings.Contains(rerr.Error(), "escape.go:1-500: not inside") {
			t.Fatalf("remote refusal lost stop path in CheckTour/outside:\nremote:\n%s\nlocal:\n%s", rerr, lerr)
		}
	})

	t.Run("kgz_abs_paths_parity_between_remote_and_local", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour: []wire.TourPart{
				stop("long", filepath.Join(remoteRoot, "a.go"), 1, 500),
				stop("miss", filepath.Join(remoteRoot, "missing.go"), 1, 2),
			},
		}
		_, rerr := dtClient.Show(ctx, req)
		_, lerr := localClient.Show(ctx, req)
		if !errors.Is(rerr, wire.ErrBadRequest) || !errors.Is(lerr, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest: remote=%v local=%v", rerr, lerr)
		}
		if rerr.Error() != lerr.Error() {
			t.Fatalf("remote and local disagree on kgz-style absolute paths:\nremote:\n%s\nlocal:\n%s", rerr, lerr)
		}
	})
}
