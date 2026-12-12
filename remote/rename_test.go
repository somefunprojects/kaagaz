package remote_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestRemoteRenameModesFolderAndDisconnect(t *testing.T) {
	// 1. Plain folder refuses cleanly.
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "a.go"), []byte("package a\nfunc Foo() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srvFolder, err := server.New(server.Options{
		Root:         folder,
		WorkspaceID:  "ws-ren-folder",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srvFolder.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rcFolder, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/folder",
		Workspace: wire.Workspace{ID: "ws-ren-folder"},
		Dial: func(ctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srvFolder.ServeStream(ctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rcFolder.Close()

	if _, err := rcFolder.Rename(ctx, "a.go", 2, 6, "Bar"); err == nil || !strings.Contains(err.Error(), "gopls") {
		t.Fatalf("folder Rename err = %v, want gopls refusal", err)
	}

	// 2. Git repo: ModeIndex & ModeOff refuse cleanly, then disconnect fails fast.
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/rem\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package rem\nfunc Foo() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-ren-repo",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	var serverConn net.Conn
	dialed := false
	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/repo",
		Workspace: wire.Workspace{ID: "ws-ren-repo"},
		Dial: func(ctx context.Context) (io.ReadWriteCloser, error) {
			if dialed {
				return nil, fmt.Errorf("disconnected")
			}
			dialed = true
			c1, c2 := net.Pipe()
			serverConn = c2
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	if err := rc.SetLookupMode(ctx, remote.LookupModeIndex); err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Rename(ctx, "a.go", 2, 6, "Bar"); err == nil || !strings.Contains(err.Error(), "turn gopls on") {
		t.Fatalf("ModeIndex Rename err = %v, want turn gopls on", err)
	}

	if err := rc.SetLookupMode(ctx, remote.LookupModeOff); err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Rename(ctx, "a.go", 2, 6, "Bar"); err == nil || !strings.Contains(err.Error(), "lookups are off") {
		t.Fatalf("ModeOff Rename err = %v, want lookups are off", err)
	}

	// Disconnect and verify fast-fail.
	_ = serverConn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rc.Status().State != remote.StateConnected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := rc.Rename(ctx, "a.go", 2, 6, "Bar"); err == nil {
		t.Fatal("expected error calling Rename while disconnected")
	}
}

func TestRemoteRenameRealGoplsEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("real gopls: not in -short")
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		home, _ := os.UserHomeDir()
		if _, serr := os.Stat(filepath.Join(home, "go", "bin", "gopls")); serr != nil {
			t.Skip("gopls not installed")
		}
	}

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/remren\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diskA := "package remren\n\nfunc Foo() int { return 1 }\n"
	diskB := "package remren\n\nfunc Use() int { return Foo() }\n"
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte(diskA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.go"), []byte(diskB), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-ren-real",
		LockDir:      t.TempDir(),
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/remren",
		Workspace: wire.Workspace{ID: "ws-ren-real"},
		Dial: func(ctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	// Unsaved overlay for a.go, disk-only for b.go.
	unsavedA := "package remren\n\n// unsaved edit\nfunc Foo() int { return 2 }\n"
	rc.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "a.go", Rev: 7, Text: unsavedA}}
	})

	resp, err := rc.Rename(ctx, "a.go", 4, 6, "Bar")
	if err != nil {
		t.Fatalf("remote Rename: %v", err)
	}
	if len(resp.Files) != 2 {
		t.Fatalf("len(resp.Files) = %d, want 2: %+v", len(resp.Files), resp.Files)
	}
	byPath := map[string]remote.WireFileEdit{}
	for _, fe := range resp.Files {
		byPath[fe.Path] = fe
	}
	fa, okA := byPath["a.go"]
	fb, okB := byPath["b.go"]
	if !okA || !okB {
		t.Fatalf("missing a.go or b.go in %+v", resp.Files)
	}
	if !fa.FromOpen || fa.FedRev != 7 || len(fa.Edits) != 1 || unsavedA[fa.Edits[0].Start:fa.Edits[0].End] != "Foo" {
		t.Fatalf("unexpected open file edit: %+v", fa)
	}
	wantHashB := remote.EncodeHash(sha256.Sum256([]byte(diskB)))
	if fb.FromOpen || fb.DiskHash != wantHashB || len(fb.Edits) != 1 || diskB[fb.Edits[0].Start:fb.Edits[0].End] != "Foo" {
		t.Fatalf("unexpected disk file edit: %+v", fb)
	}
}
