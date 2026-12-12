package remote_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG: Creating a new file in an EXISTING folder over remoteStore fails
// permanently: remoteStore.Read drops id.Entry when !id.Exists
// (remote/store.go:45-47), so baseOf gives no base; first cmd-S asks
// (remoteStore is not an ExclusiveCreator); second cmd-S (the answer)
// calls answerAway -> d.rebind, which always returns ok=false on a
// non-Local store and refuses forever.
func TestZZRWRemoteNewFileInExistingDirSaves(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-1",
		Machine:      "mach-1",
		PollInterval: time.Hour,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	dial, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         dial,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	p := filepath.Join(root, "new.go")
	doc, err := view.OpenDocument(ctx, client.Store(), p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	snap := doc.Buf.Snapshot()
	ch, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "package p\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: ch}); err != nil {
		t.Fatal(err)
	}

	// First cmd-S (and if asked, second cmd-S as the answer) must create p.
	doc.Save(false)
	doc.WaitSave()
	if doc.DiskConflict() {
		doc.Save(false)
		doc.WaitSave()
	}

	got, err := os.ReadFile(p)
	if err != nil || string(got) != "package p\n" {
		sv, why := doc.Status()
		t.Fatalf("BIG: remote new file in existing dir could not be saved: err=%v data=%q Status=(%v, %q)", err, got, sv, why)
	}
}
