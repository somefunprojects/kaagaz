package embed

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
)

// BIG 7: In remote mode, Options.Root is a path on the REMOTE machine while
// Options.StateDir is on the LOCAL machine. stateDir() still runs lexical
// inside(dir) against Options.Root even when local == false, rejecting valid
// local StateDirs whenever the remote Root string happens to be a lexical
// prefix of the local StateDir (e.g. remote Root "/" or a colliding home/tmp
// prefix).
func TestRevRemoteStateDirNotRejectedByRemoteRootPrefix(t *testing.T) {
	serverRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(serverRoot, "hello.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Local StateDir is inside a local temp dir; suppose the remote workspace
	// happens to live at the parent path on the remote machine.
	localBase := t.TempDir()
	localStateDir := filepath.Join(localBase, "state")

	srv, err := server.New(server.Options{
		Root:         serverRoot,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: localBase, // remote machine's POSIX path happens to share prefix with local StateDir
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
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

	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     localBase,
		Remote:   client,
		StateDir: localStateDir,
	}, fm.make)
	if err != nil {
		t.Fatalf("newEditor with Remote and local StateDir sharing lexical prefix with remote Root failed: %v", err)
	}
	closeOK(t, ed)
	<-ed.Done()
}
