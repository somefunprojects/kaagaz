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

// Review round 2 (remote/server/dt.go ShowTour path confinement):
//  1. dtBridge.Show overwrites n.Path = rel when s.confine returns nil, stripping
//     ./ or sub/../ prefixes from error messages (disagreeing with local
//     ShowTour and remote Resolve).
//  2. dtBridge.Show replaces NUL-containing paths with the short ASCII sentinel
//     when s.confine returns ErrOutside, bypassing refShape's wire.Refused
//     ("not a usable path") and returning wire.Outside instead.
func TestZZTourAll2RemoteShowTourPathParity(t *testing.T) {
	parent := t.TempDir()
	remoteRoot := filepath.Join(parent, "repo")
	subDir := filepath.Join(remoteRoot, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var lines strings.Builder
	for i := 1; i <= 15; i++ {
		lines.WriteString("line\n")
	}
	if err := os.WriteFile(filepath.Join(remoteRoot, "a.go"), []byte(lines.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         remoteRoot,
		WorkspaceID:  "ws-remote-paths2",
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

	dtL := inproc.Listen("remote-tour-paths2-dt")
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
		Peer:      "dt-remote-paths2",
		Workspace: wire.Workspace{ID: "ws-remote-paths2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dtClient.Close()

	localEd := newRig(t, Options{Root: remoteRoot})
	localL := inproc.Listen("local-tour-paths2")
	if err := localEd.ed.Serve(ctx, localL, ServeOptions{Workspace: "ws-local-paths2", Lookups: LookupIndex}); err != nil {
		t.Fatal(err)
	}
	localEd.open("a.go", Lines{From: 1, To: 1})
	localClient, err := dial(t, localL, "ws-local-paths2", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	defer localClient.Close()

	stop := func(text, path string, from, to int) wire.TourPart {
		return wire.TourPart{Text: text, Stop: &wire.Ref{Path: path, Lines: &wire.LineRange{From: from, To: to}}}
	}

	t.Run("uncleaned_relative_path_preserved_in_refusal", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour: []wire.TourPart{
				stop("long", "./a.go", 1, 500),
				stop("miss", "sub/../missing.go", 1, 2),
			},
		}
		_, lerr := localClient.Show(ctx, req)
		_, rerr := dtClient.Show(ctx, req)
		if !errors.Is(lerr, wire.ErrBadRequest) || !errors.Is(rerr, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest: local=%v remote=%v", lerr, rerr)
		}
		if rerr.Error() != lerr.Error() {
			t.Fatalf("remote and local disagree on uncleaned relative stop paths:\nremote:\n%s\nlocal:\n%s", rerr, lerr)
		}
	})

	t.Run("nul_byte_path_refused_not_outside", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour:  []wire.TourPart{stop("nul", "a\x00b", 1, 2)},
		}
		_, lerr := localClient.Show(ctx, req)
		_, rerr := dtClient.Show(ctx, req)
		if !errors.Is(lerr, wire.ErrBadRequest) {
			t.Fatalf("local expected ErrBadRequest (refused), got %v", lerr)
		}
		if !errors.Is(rerr, wire.ErrBadRequest) || !strings.Contains(rerr.Error(), "not a usable path") {
			t.Fatalf("remote masked NUL path as outside instead of refused:\nremote: %v\nlocal: %v", rerr, lerr)
		}
	})
}
