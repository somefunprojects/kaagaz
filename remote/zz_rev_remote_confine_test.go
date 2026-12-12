package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// zzRevConnect starts srv on a pipe and returns a connected client rooted at
// root.
func zzRevConnect(t *testing.T, srv *server.Server, root string) (*remote.Client, context.Context) {
	t.Helper()
	dial, stop := startPipeServer(t, srv)
	t.Cleanup(stop)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         dial,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
	return client, ctx
}

// A symlink inside the workspace whose relative target is
// "a/../../outside/secret.txt", where "a" is itself a symlink to "d1/d2".
// By POSIX (and by Server.confine's resolvePOSIX) it names
// <root>/outside/secret.txt, inside the workspace, so confine accepts it.
// But confine hands the store the unresolved name <root>/link, and
// filestore.Local's resolve joins the link target lexically
// (filepath.Join(dir, target) collapses "a/.." before "a" is evaluated), so the
// store opens <root>/../outside/secret.txt: a file outside the workspace.
func TestZZRevRemoteSymlinkTargetDotDotEscapesThroughStore(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "ws")
	for _, d := range []string{
		filepath.Join(root, "d1", "d2"),
		filepath.Join(root, "outside"),
		filepath.Join(base, "outside"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "outside", "secret.txt"), []byte("inside-workspace"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "outside", "secret.txt"), []byte("OUTSIDE_SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("d1/d2", filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a/../../outside/secret.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a/../../outside/new.txt", filepath.Join(root, "newlink")); err != nil {
		t.Fatal(err)
	}
	// Setup check: the kernel resolves the link inside the workspace.
	if got, err := os.ReadFile(filepath.Join(root, "link")); err != nil || string(got) != "inside-workspace" {
		t.Fatalf("setup: kernel read of link = %q, %v; want inside-workspace", got, err)
	}

	srv, err := server.New(server.Options{Root: root, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	client, ctx := zzRevConnect(t, srv, root)
	st := client.Store()

	t.Run("read", func(t *testing.T) {
		data, _, err := st.Read(ctx, filepath.Join(root, "link"))
		if bytes.Contains(data, []byte("OUTSIDE_SECRET")) {
			t.Fatalf("remote Read of %s returned the file outside the workspace (%q): confine checked the POSIX target, the store opened the lexical one", "link", data)
		}
		if err != nil && !errors.Is(err, wire.ErrOutside) {
			t.Fatalf("Read: unexpected error %v", err)
		}
	})

	t.Run("replace", func(t *testing.T) {
		content := []byte("pwn")
		h := sha256.Sum256(content)
		_, err := st.Replace(ctx, filepath.Join(root, "newlink"), filestore.Expect{Absent: true}, h, content, filestore.Options{})
		if _, serr := os.Stat(filepath.Join(base, "outside", "new.txt")); serr == nil {
			t.Fatalf("remote Replace through newlink created %s outside the workspace (err=%v)", filepath.Join(base, "outside", "new.txt"), err)
		}
	})
}

// zzRevSwapStore stands in for an agent on the remote machine that replaces a
// workspace directory with a symlink to elsewhere between the server's
// confinement check and the store's use of the path. The swap runs inside
// Read, i.e. after Server.confine returned.
type zzRevSwapStore struct {
	filestore.Local
	armed atomic.Bool
	swap  func()
}

func (s *zzRevSwapStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if s.armed.CompareAndSwap(true, false) {
		s.swap()
	}
	return s.Local.Read(ctx, name)
}

// Server.confine resolves the path once and then passes a path string to the
// store, which walks it again from "/" following symlinks: a parent directory
// replaced by a symlink between check and use makes the read land outside the
// workspace. The promise is "never reads outside the root", including
// symlinked parents created between check and use.
func TestZZRevRemoteParentSwappedForSymlinkAfterConfine(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "ws")
	outside := filepath.Join(base, "elsewhere")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "f.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "f.txt"), []byte("OUTSIDE_SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := &zzRevSwapStore{Local: filestore.Local{Poll: 50 * time.Millisecond}}
	store.swap = func() {
		if err := os.Rename(filepath.Join(root, "sub"), filepath.Join(root, "sub-old")); err != nil {
			t.Errorf("swap rename: %v", err)
			return
		}
		if err := os.Symlink(outside, filepath.Join(root, "sub")); err != nil {
			t.Errorf("swap symlink: %v", err)
		}
	}
	srv, err := server.New(server.Options{Root: root, PingInterval: -1, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	client, ctx := zzRevConnect(t, srv, root)

	store.armed.Store(true)
	data, _, err := client.Store().Read(ctx, filepath.Join(root, "sub", "f.txt"))
	if bytes.Contains(data, []byte("OUTSIDE_SECRET")) {
		t.Fatalf("remote Read returned %q from outside the workspace: sub/ became a symlink after confine and the store followed it (err=%v)", data, err)
	}
}
