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

func TestCutARemoteResolveRefAndAbsOpenPreserveDotDot(t *testing.T) {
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
	if err := os.WriteFile(filepath.Join(remoteRepo, "target.txt"), []byte("decoy at root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRepo, "sub", "target.txt"), []byte("line1\nline2\nline3\n"), 0o644); err != nil {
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
		WorkspaceID:  "ws-embed-resolve-dotdot",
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

	// 1. Before any workspace exists, remoteEditor.Resolve uses resolveRemoteRef.
	re := remoteEditor{e: ed}
	res, err := re.Resolve(ctx, wire.ResolveRequest{
		Refs: []wire.Ref{
			{Path: "inner/../target.txt", Lines: &wire.LineRange{From: 2, To: 2}},
			{Path: virtualRoot + "/inner/../target.txt", Lines: &wire.LineRange{From: 2, To: 2}},
			{Path: "escape/../secret.txt", Lines: &wire.LineRange{From: 1, To: 1}},
		},
	})
	if err != nil {
		t.Fatalf("remoteEditor.Resolve: %v", err)
	}
	if len(res.Items) != 3 {
		t.Fatalf("Resolve items = %d, want 3", len(res.Items))
	}
	for _, idx := range []int{0, 1} {
		it := res.Items[idx]
		if it.State != wire.Found || it.Total != 4 || it.Path != "inner/../target.txt" {
			t.Fatalf("item[%d] = %+v, want Found Total=4 Path=inner/../target.txt", idx, it)
		}
	}
	if res.Items[2].State != wire.Outside {
		t.Fatalf("item[2] = %+v, want wire.Outside", res.Items[2])
	}

	// 2. Absolute remote Open with escaping symlink+".." is rejected with wire.ErrOutside.
	if err := ed.Open(virtualRoot+"/escape/../secret.txt", Lines{From: 1, To: 1}); err != nil {
		if !errors.Is(err, wire.ErrOutside) {
			t.Fatalf("Open(abs escape) sync err = %v, want wire.ErrOutside", err)
		}
	} else {
		select {
		case ev := <-events:
			if ev.Kind != EvOpenFailed || !errors.Is(ev.Err, wire.ErrOutside) {
				t.Fatalf("Open(abs escape) ev = %+v, want EvOpenFailed(ErrOutside)", ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timeout waiting for Open(abs escape)")
		}
	}

	// 3. Absolute remote Open with in-workspace symlink+".." opens real sub/target.txt (4 lines, not 2-line decoy).
	if err := ed.Open(virtualRoot+"/inner/../target.txt", Lines{From: 1, To: 1}); err != nil {
		t.Fatalf("Open(abs inner/../target.txt): %v", err)
	}
	select {
	case ev := <-events:
		if ev.Kind != EvOpened || ev.Path != "inner/../target.txt" {
			t.Fatalf("Open(abs inner/../target.txt) ev = %+v, want EvOpened(inner/../target.txt)", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for Open(abs inner/../target.txt)")
	}
	ws := ed.cl.ws.Load()
	if ws == nil {
		t.Fatal("workspace not created")
	}
	doc := ws.DocumentOf("inner/../target.txt")
	if doc == nil {
		t.Fatal("DocumentOf(inner/../target.txt) = nil")
	}
	if got := doc.Buf.Snapshot().Text().String(); got != "line1\nline2\nline3\n" {
		t.Fatalf("opened content = %q, want real sub/target.txt", got)
	}
}
