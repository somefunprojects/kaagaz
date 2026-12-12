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

// Attack case 5: a remote editor path (remote/server ServeDTListener ->
// remote.Client -> embed Editor) gives the same set of refusal reasons for
// mixed limit + per-stop tour errors, and still shows a good tour.
func TestRemoteTourRefusalAllReasons(t *testing.T) {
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
	if err := os.WriteFile(filepath.Join(remoteRoot, "b.go"), []byte(lines.String()), 0o644); err != nil {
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
		WorkspaceID:  "ws-remote-tour",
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

	dtL := inproc.Listen("remote-tour-dt")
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
		Peer:      "dt-remote-tour",
		Workspace: wire.Workspace{ID: "ws-remote-tour"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dtClient.Close()

	stop := func(text, path string, from, to int) wire.TourPart {
		return wire.TourPart{Text: text, Stop: &wire.Ref{Path: path, Lines: &wire.LineRange{From: from, To: to}}}
	}

	// Local editor on the same repo (for comparing the exact reason set).
	localEd := newRig(t, Options{Root: remoteRoot})
	localL := inproc.Listen("local-tour-cmp")
	if err := localEd.ed.Serve(ctx, localL, ServeOptions{Workspace: "ws-local-tour", Lookups: LookupIndex}); err != nil {
		t.Fatal(err)
	}
	localEd.open("a.go", Lines{From: 1, To: 1})
	localClient, err := dial(t, localL, "ws-local-tour", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	defer localClient.Close()

	t.Run("500_line_and_missing", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour:  []wire.TourPart{stop("long", "a.go", 1, 500), stop("miss", "missing.go", 1, 2)},
		}
		_, rerr := dtClient.Show(ctx, req)
		_, lerr := localClient.Show(ctx, req)
		if !errors.Is(rerr, wire.ErrBadRequest) || !errors.Is(lerr, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest: remote=%v local=%v", rerr, lerr)
		}
		if rerr.Error() != lerr.Error() {
			t.Fatalf("remote and local disagree:\nremote:\n%s\nlocal:\n%s", rerr, lerr)
		}
		for _, want := range []string{"names 500 lines (limit 60)", "out-of-range a.go:1-500: the file has 16 line(s)", "missing      missing.go:1-2: no such file"} {
			if !strings.Contains(rerr.Error(), want) {
				t.Fatalf("remote refusal missing %q:\n%s", want, rerr)
			}
		}
	})

	t.Run("13_stops_and_missing", func(t *testing.T) {
		var parts []wire.TourPart
		for i := 1; i <= wire.TourMaxStops; i++ {
			parts = append(parts, stop("ok", "b.go", i, i))
		}
		parts = append(parts, stop("missing", "missing_13.go", 1, 1))
		_, rerr := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: parts})
		_, lerr := localClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: parts})
		if !errors.Is(rerr, wire.ErrBadRequest) || !errors.Is(lerr, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest: remote=%v local=%v", rerr, lerr)
		}
		if rerr.Error() != lerr.Error() {
			t.Fatalf("remote and local disagree:\nremote:\n%s\nlocal:\n%s", rerr, lerr)
		}
		for _, want := range []string{"13 stops (limit 12)", "missing      missing_13.go:1: no such file"} {
			if !strings.Contains(rerr.Error(), want) {
				t.Fatalf("remote refusal missing %q:\n%s", want, rerr)
			}
		}
	})

	t.Run("13_stops_and_outside_symlink", func(t *testing.T) {
		var parts []wire.TourPart
		for i := 1; i <= wire.TourMaxStops; i++ {
			parts = append(parts, stop("ok", "b.go", i, i))
		}
		parts = append(parts, stop("escape", "escape.go", 1, 1))
		_, err := dtClient.Show(ctx, wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: parts})
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest, got %v", err)
		}
		for _, want := range []string{"13 stops (limit 12)", "outside", "not inside the workspace"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("remote refusal missing %q:\n%s", want, err)
			}
		}
	})

	t.Run("both_too_long_and_missing", func(t *testing.T) {
		_, err := dtClient.Show(ctx, wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour:  []wire.TourPart{stop("both", "missing.go", 1, 500)},
		})
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest, got %v", err)
		}
		msg := err.Error()
		if strings.Count(msg, "names 500 lines (limit 60)") != 1 || strings.Count(msg, "no such file") != 1 {
			t.Fatalf("expected each reason once, got:\n%s", msg)
		}
	})

	t.Run("good_tour_shows", func(t *testing.T) {
		v, err := dtClient.Show(ctx, wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "Good Remote Tour",
			Tour:  []wire.TourPart{stop("first", "a.go", 1, 3), stop("second", "b.go", 2, 4)},
		})
		if err != nil {
			t.Fatalf("good remote tour failed: %v", err)
		}
		if v.Kind != wire.ShowTour || len(v.Refs) != 2 {
			t.Fatalf("unexpected ViewInfo: %+v", v)
		}
	})
}
