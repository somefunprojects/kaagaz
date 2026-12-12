package embed

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

type remoteConflictStore struct {
	filestore.Store
	conflictPath string
	remoteDisk   string
	mutated      atomic.Bool
}

func (s *remoteConflictStore) Unwrap() filestore.Store { return s.Store }

func (s *remoteConflictStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if name == s.conflictPath && s.mutated.CompareAndSwap(false, true) {
		// Mutate the remote file on disk right before remoteStore sends OpFSReplace -> server returns WireFSError(ErrChanged).
		_ = os.WriteFile(s.remoteDisk, []byte("package p\n// mutated remotely\n"), 0o644)
	}
	return s.Store.Replace(ctx, name, expect, h, content, opt)
}

// Attack 5: Remote workspace end-to-end Replace across files over real
// remote/server + remote.Client (remoteStore + rc.Search):
//   - Part 1 (embed.Editor with Options.Remote): open remote file edited
//     in-memory (Modified() == true, remote disk untouched) + unopened remote
//     file atomically replaced via remoteStore.
//   - Part 2 (real remoteStore + remote/server conflict): concurrent edit on
//     the remote disk between Read and Replace returns filestore.ErrChanged
//     over the wire; the remote file is NOT overwritten and the failure is
//     reported honestly.
func TestRemoteReplaceAcrossFilesEndToEnd(t *testing.T) {
	remoteRoot := t.TempDir()
	files := map[string]string{
		"open.go":     "package p\nvar x = oldToken\n",
		"disk.go":     "package p\nvar y = oldToken\nvar z = OLDTOKEN\n",
		"conflict.go": "package p\nvar c = conflictToken\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(remoteRoot, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	localStateDir := t.TempDir()

	srv, err := server.New(server.Options{
		Root:         remoteRoot,
		WorkspaceID:  "ws-repl-remote",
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

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: remoteRoot,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		BackoffMin:   20 * time.Millisecond,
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
		Root:     remoteRoot,
		Remote:   client,
		StateDir: localStateDir,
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
		ed.CloseDiscard()
		<-ed.Done()
	}()

	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("open.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-opened:
		if ev.Kind != EvOpened || ev.Path != "open.go" {
			t.Fatalf("expected EvOpened open.go, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvOpened")
	}

	step := func(fn func(h port.Host, w *ui.Workspace)) {
		done := make(chan struct{})
		ed.cl.do(func(h port.Host, w *ui.Workspace) {
			fn(h, w)
			close(done)
		})
		<-done
	}
	waitIdle := func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var busy bool
			step(func(_ port.Host, w *ui.Workspace) { busy = w.Busy() })
			if !busy {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("timed out waiting for remote workspace to settle")
	}

	// Part 1: Replace "oldtoken" -> "newToken" across open.go (in-memory) and disk.go (remoteStore).
	step(func(h port.Host, w *ui.Workspace) {
		w.Run(h, ui.CmdReplaceInFiles)
		w.Event(h, port.KeyEvent{Key: port.KeyTab})
		a, b := w.TextInput().Selection()
		w.TextInput().ReplaceText(a, b, "oldtoken")
		w.Event(h, port.KeyEvent{Key: port.KeyTab})
		a, b = w.TextInput().Selection()
		w.TextInput().ReplaceText(a, b, "newToken")
		w.Event(h, port.KeyEvent{Key: port.KeyEnter})
	})
	waitIdle()

	var previewMsg string
	step(func(_ port.Host, w *ui.Workspace) { previewMsg = w.FindCount() })
	if !strings.Contains(previewMsg, "3 matches in 2 files") {
		t.Fatalf("remote preview = %q, want 3 matches in 2 files", previewMsg)
	}

	step(func(h port.Host, w *ui.Workspace) {
		w.Event(h, port.KeyEvent{Key: port.KeyEnter, Mods: port.ModCmd | port.ModAlt})
	})
	waitIdle()

	var applyMsg, openText string
	var openDirty bool
	step(func(_ port.Host, w *ui.Workspace) {
		applyMsg = w.FindCount()
		openText = w.Text()
		openDirty = len(w.Dirty()) > 0
	})
	if !strings.Contains(applyMsg, "replaced 3 in 2 files") {
		t.Fatalf("remote apply summary = %q", applyMsg)
	}
	if !strings.Contains(openText, "newToken") || !openDirty {
		t.Fatalf("open.go not edited in-memory: dirty=%v text=%q", openDirty, openText)
	}
	if got, _ := os.ReadFile(filepath.Join(remoteRoot, "open.go")); string(got) != files["open.go"] {
		t.Fatalf("remote open.go disk touched before save: %q", string(got))
	}
	if got, _ := os.ReadFile(filepath.Join(remoteRoot, "disk.go")); string(got) != "package p\nvar y = newToken\nvar z = newToken\n" {
		t.Fatalf("remote disk.go = %q", string(got))
	}
	// R95: Close() refuses because open.go has unsaved in-memory edits from Replace across files.
	if err := ed.Close(); err == nil {
		t.Fatal("R95: expected Close() to refuse while open.go has unsaved replace edits")
	}

	// Part 2: Concurrent conflict on conflict.go over real remote/server + remoteStore.
	// Wrap client.Store() in remoteConflictStore so conflict.go changes on remote disk
	// right before OpFSReplace travels over the wire.
	conflictHook := &remoteConflictStore{
		Store:        client.Store(),
		conflictPath: filepath.Join(remoteRoot, "conflict.go"),
		remoteDisk:   filepath.Join(remoteRoot, "conflict.go"),
	}
	opened2 := make(chan Event, 4)
	fm2 := &fakeMaker{}
	ed2, err := newEditor(Options{
		Root:     remoteRoot,
		Store:    conflictHook,
		StateDir: t.TempDir(),
		OnEvent: func(ev Event) {
			if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
				opened2 <- ev
			}
		},
	}, fm2.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ed2.Close()
		<-ed2.Done()
	}()
	if err := ed2.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed2.Open("open.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-opened2:
		if ev.Kind != EvOpened {
			t.Fatalf("expected EvOpened, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvOpened (ed2)")
	}
	ui.NewControl(ed2.cl.ws.Load(), wire.NewHub(nil)).SetSearch(client.Search)

	step2 := func(fn func(h port.Host, w *ui.Workspace)) {
		done := make(chan struct{})
		ed2.cl.do(func(h port.Host, w *ui.Workspace) {
			fn(h, w)
			close(done)
		})
		<-done
	}
	waitIdle2 := func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var busy bool
			step2(func(_ port.Host, w *ui.Workspace) { busy = w.Busy() })
			if !busy {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("timed out waiting for ed2 to settle")
	}

	step2(func(h port.Host, w *ui.Workspace) {
		w.Run(h, ui.CmdReplaceInFiles)
		w.Event(h, port.KeyEvent{Key: port.KeyTab})
		a, b := w.TextInput().Selection()
		w.TextInput().ReplaceText(a, b, "conflictToken")
		w.Event(h, port.KeyEvent{Key: port.KeyTab})
		a, b = w.TextInput().Selection()
		w.TextInput().ReplaceText(a, b, "neverWritten")
		w.Event(h, port.KeyEvent{Key: port.KeyEnter})
	})
	waitIdle2()

	step2(func(h port.Host, w *ui.Workspace) {
		w.Event(h, port.KeyEvent{Key: port.KeyEnter, Mods: port.ModCmd | port.ModAlt})
	})
	waitIdle2()

	var conflictMsg string
	step2(func(_ port.Host, w *ui.Workspace) { conflictMsg = w.FindCount() })
	for _, want := range []string{"replaced 0 in 0 files", "1 failed:", "conflict.go (changed on disk)"} {
		if !strings.Contains(conflictMsg, want) {
			t.Fatalf("remote conflict summary = %q, missing %q", conflictMsg, want)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(remoteRoot, "conflict.go")); string(got) != "package p\n// mutated remotely\n" {
		t.Fatalf("remote conflict.go was overwritten! got %q", string(got))
	}
}
