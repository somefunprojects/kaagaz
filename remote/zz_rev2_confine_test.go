package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

type zzRev2HookStore struct {
	filestore.Local
	repArmed  atomic.Bool
	beforeRep func()
	remArmed  atomic.Bool
	beforeRem func()
}

func (s *zzRev2HookStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if s.repArmed.CompareAndSwap(true, false) && s.beforeRep != nil {
		s.beforeRep()
	}
	return s.Local.Replace(ctx, name, expect, newHash, content, opt)
}

func (s *zzRev2HookStore) RemoveLeftovers(ctx context.Context, name string) error {
	if s.remArmed.CompareAndSwap(true, false) && s.beforeRem != nil {
		s.beforeRem()
	}
	return s.Local.RemoveLeftovers(ctx, name)
}

// handleReplace and handleRemoveLeftovers invoke custom Options.Store without
// verifying confinement, so swapping a parent directory for a symlink outside
// Root between Server.confine and the store call writes or deletes files
// outside Root.
func TestZZRev2_CustomStoreReplaceAndRemoveLeftoversConfined(t *testing.T) {
	t.Run("replace_after_confine", func(t *testing.T) {
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(base, "ws")
		outside := filepath.Join(base, "outside")
		if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}

		store := &zzRev2HookStore{
			beforeRep: func() {
				_ = os.Rename(filepath.Join(root, "sub"), filepath.Join(root, "sub-old"))
				_ = os.Symlink(outside, filepath.Join(root, "sub"))
			},
		}
		srv, err := server.New(server.Options{Root: root, PingInterval: -1, Store: store})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		client, ctx := zzRevConnect(t, srv, root)

		content := []byte("escaped write")
		h := sha256.Sum256(content)
		store.repArmed.Store(true)
		_, rerr := client.Store().Replace(ctx, filepath.Join(root, "sub", "pwn.txt"), filestore.Expect{Absent: true}, h, content, filestore.Options{})
		if _, serr := os.Stat(filepath.Join(outside, "pwn.txt")); serr == nil {
			t.Fatalf("custom Options.Store Replace escaped Root and created %s (err=%v)", filepath.Join(outside, "pwn.txt"), rerr)
		}
		if !errors.Is(rerr, wire.ErrOutside) {
			t.Fatalf("Replace err = %v, want wire.ErrOutside", rerr)
		}
	})

	t.Run("remove_leftovers_after_confine", func(t *testing.T) {
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(base, "ws")
		outside := filepath.Join(base, "outside")
		if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte("f.txt"))
		leftover := filepath.Join(outside, ".dtsave-"+hex.EncodeToString(sum[:8])+"-00000001")
		if err := os.WriteFile(leftover, []byte("precious"), 0o644); err != nil {
			t.Fatal(err)
		}

		store := &zzRev2HookStore{
			beforeRem: func() {
				_ = os.Rename(filepath.Join(root, "sub"), filepath.Join(root, "sub-old"))
				_ = os.Symlink(outside, filepath.Join(root, "sub"))
			},
		}
		srv, err := server.New(server.Options{Root: root, PingInterval: -1, Store: store})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		client, ctx := zzRevConnect(t, srv, root)

		store.remArmed.Store(true)
		rerr := client.Store().RemoveLeftovers(ctx, filepath.Join(root, "sub", "f.txt"))
		if _, serr := os.Stat(leftover); errors.Is(serr, os.ErrNotExist) {
			t.Fatalf("custom Options.Store RemoveLeftovers escaped Root and deleted %s (err=%v)", leftover, rerr)
		}
		if !errors.Is(rerr, wire.ErrOutside) {
			t.Fatalf("RemoveLeftovers err = %v, want wire.ErrOutside", rerr)
		}
	})
}

// verifyCustomStore returns nil when id.Exists is true and cid.Exists is false
// (e.g. the symlinked parent was removed/replaced after Read read the outside
// file and before verifyCustomStore ran Stat), leaking outside file contents.
func TestZZRev2_CustomStoreVerifyCatchesDisappearedTargetAfterRead(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "ws")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("OUTSIDE_SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &zzRevSwapReadTwice{
		before: func() {
			_ = os.Rename(filepath.Join(root, "sub"), filepath.Join(root, "sub-empty"))
			_ = os.Symlink(outside, filepath.Join(root, "sub"))
		},
		after: func() {
			_ = os.Remove(filepath.Join(root, "sub"))
			_ = os.Rename(filepath.Join(root, "sub-empty"), filepath.Join(root, "sub"))
		},
	}
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{Root: root, PingInterval: -1, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	client, ctx := zzRevConnect(t, srv, root)

	st.armed.Store(true)
	data, _, rerr := client.Store().Read(ctx, filepath.Join(root, "sub", "secret.txt"))
	if bytes.Contains(data, []byte("OUTSIDE_SECRET")) {
		t.Fatalf("custom store Read leaked outside secret (%q) when target disappeared before verifyCustomStore (err=%v)", data, rerr)
	}
	if !errors.Is(rerr, wire.ErrOutside) {
		t.Fatalf("Read err = %v, want wire.ErrOutside", rerr)
	}
}

type zzRevSwapReadTwice struct {
	filestore.Local
	armed  atomic.Bool
	before func()
	after  func()
}

func (s *zzRevSwapReadTwice) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if s.armed.CompareAndSwap(true, false) {
		s.before()
		data, id, err := s.Local.Read(ctx, name)
		s.after()
		return data, id, err
	}
	return s.Local.Read(ctx, name)
}

// POSIX requires every intermediate component before ".." to exist:
// "missing/../secret.txt" must fail (not found), not collapse "missing/.."
// lexically to "secret.txt".
func TestZZRev2_RemoteMissingDirDotDotDoesNotResolve(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{Root: root, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	client, ctx := zzRevConnect(t, srv, root)

	// Pass an uncleaned path with "missing/../secret.txt" so posixpath.Rel
	// sends it intact to the server.
	data, id, err := client.Store().Read(ctx, root+"/missing/../secret.txt")
	if err == nil && id.Exists {
		t.Fatalf("remote Read(missing/../secret.txt) returned Exists=true data=%q; POSIX requires ENOENT when intermediate directory does not exist", data)
	}
}
