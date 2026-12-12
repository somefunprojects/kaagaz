package embed

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func TestRemoteLookupEmbedEndToEnd(t *testing.T) {
	remoteRepo := t.TempDir()
	runGitEmbed(t, remoteRepo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(remoteRepo, "go.mod"), []byte("module example.com/embedlookup\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRepo, "helper.go"), []byte("package embedlookup\n\nfunc RemoteTarget() int {\n\treturn 7\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRepo, "caller.go"), []byte("package embedlookup\n\nfunc Use() int {\n\treturn RemoteTarget()\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitEmbed(t, remoteRepo, "add", ".")
	runGitEmbed(t, remoteRepo, "commit", "-m", "initial")

	localStateDir := t.TempDir()
	virtualRoot := "/remote/host/embedlookup"

	srv, err := server.New(server.Options{
		Root:         remoteRepo,
		WorkspaceID:  "ws-embed-lk",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeGopls,
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dtL := inproc.Listen("embed-dt-lookup")
	defer dtL.Close()
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()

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

	opened := make(chan Event, 8)
	lookupEvs := make(chan LookupStatus, 16)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     virtualRoot,
		Remote:   client,
		StateDir: localStateDir,
		OnEvent: func(ev Event) {
			switch ev.Kind {
			case EvOpened, EvOpenFailed:
				opened <- ev
			case EvLookups:
				lookupEvs <- ev.Lookups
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

	// 1. SetLookupMode(LookupIndex) routes through remote.Client and fires EvLookups("off").
	ed.SetLookupMode(LookupIndex)
	select {
	case st := <-lookupEvs:
		if st != front.StatusOff {
			t.Fatalf("EvLookups = %q, want %q", st, front.StatusOff)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvLookups(off)")
	}
	if got := ed.LookupStatus(); got != front.StatusOff {
		t.Fatalf("Editor.LookupStatus = %q, want %q", got, front.StatusOff)
	}

	// 2. Open helper.go so workspace + ctl.SetDef + rc.SetUnsaved are wired.
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("helper.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-opened:
		if ev.Kind != EvOpened || ev.Path != "helper.go" {
			t.Fatalf("expected EvOpened helper.go, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvOpened")
	}

	// 3. Verify dt def + dt refs + dt def --show (ShowRefs) over ServeDTListener.
	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dtClient, err := wire.NewClient(ctx, rw, wire.Options{
		Peer:      "dt-embed-lk",
		Workspace: wire.Workspace{ID: "ws-embed-lk"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dtClient.Close()

	defRes, err := dtClient.Def(ctx, wire.SymbolRequest{Name: "RemoteTarget"})
	if err != nil {
		t.Fatalf("dt Def: %v", err)
	}
	// gopls-wait (2026-12-01): index mode is search only, so def and refs refuse;
	// --show is driven by a search's hits instead
	if defRes.Layer != "" || defRes.Fallback != "search only in this editor (gopls is off)" || len(defRes.Groups) == 0 || len(defRes.Groups[0].Hits) != 0 {
		t.Fatalf("dt Def in index mode: %+v", defRes)
	}
	refsRes, err := dtClient.Search(ctx, wire.SearchRequest{Pattern: "RemoteTarget"})
	if err != nil {
		t.Fatalf("dt search: %v", err)
	}
	refs, _ := wire.HitRefs(refsRes)
	if len(refs) < 2 {
		t.Fatalf("expected >= 2 hits for RemoteTarget, got %+v", refs)
	}
	vi, err := dtClient.Show(ctx, wire.ShowRequest{
		Kind: wire.ShowRefs,
		Refs: refs,
		From: wire.Origin{Program: "dt refs --show"},
	})
	if err != nil {
		t.Fatalf("dt refs --show: %v", err)
	}
	if vi.Kind != wire.ShowRefs {
		t.Fatalf("ShowRefs ViewInfo.Kind = %v, want ShowRefs", vi.Kind)
	}

	// 4. Make an unsaved edit to helper.go in the embedded editor, then verify dt Def sees it (R67a Stale=true).
	if err := ed.Open("helper.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatalf("re-open helper.go: %v", err)
	}
	select {
	case ev := <-opened:
		if ev.Kind != EvOpened || ev.Path != "helper.go" {
			t.Fatalf("expected EvOpened helper.go, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvOpened helper.go")
	}
	fm.made[0].typeText("// unsaved\n")
	if len(ed.Unsaved()) == 0 {
		t.Fatalf("expected helper.go to be unsaved after typing")
	}

	defDirty, err := dtClient.Def(ctx, wire.SymbolRequest{Name: "RemoteTarget"})
	if err != nil {
		t.Fatalf("dt Def with unsaved edit: %v", err)
	}
	if len(defDirty.Groups) == 0 || len(defDirty.Groups[0].Hits) == 0 || !defDirty.Groups[0].Hits[0].Stale {
		t.Fatalf("expected dt Def to mark hit in unsaved helper.go Stale=true, got %+v", defDirty)
	}

	// 5. StopLookups routes through remote.Client without blocking or panicking.
	ed.StopLookups()

	// 6. CloseDiscard clears remote unsaved hook so subsequent dt Def sees clean disk.
	ed.CloseDiscard()
	<-ed.Done()

	defAfterClose, err := dtClient.Def(ctx, wire.SymbolRequest{Name: "RemoteTarget"})
	if err != nil {
		t.Fatalf("dt Def after CloseDiscard: %v", err)
	}
	// gopls-wait: no unsaved helper.go any more, so the name goes to gopls (refused here), not to the unsaved-definition list
	if defAfterClose.Fallback != "search only in this editor (gopls is off)" || len(defAfterClose.Groups) == 0 || len(defAfterClose.Groups[0].Hits) != 0 {
		t.Fatalf("expected clean disk hit after Editor.CloseDiscard cleared unsaved hook, got %+v", defAfterClose)
	}
}
