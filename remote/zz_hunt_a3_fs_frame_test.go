package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

type huntA3PeerHandler func(context.Context, *wire.Request) (any, error)

func (f huntA3PeerHandler) Handle(ctx context.Context, req *wire.Request) (any, error) {
	return f(ctx, req)
}

// BIG: remote/server/fs.go (handleRead) and remote/store.go (Replace) decide
// between inline and bulk transfers using the fixed 64 KiB BulkThreshold
// instead of the negotiated wire.Peer MaxFrame (and base64 expansion). Over a
// peer with negotiated MaxFrame smaller than BulkThreshold (e.g. 8 KiB), a
// 10 KiB read fails with CodeInternal ("the answer is larger than a frame")
// and a 10 KiB Store.Replace fails instead of streaming over bulk frames.
func TestZZHuntA3ReadAndReplaceRespectNegotiatedMaxFrame(t *testing.T) {
	dir := t.TempDir()
	payload := bytes.Repeat([]byte("abcdefghij"), 1024) // 10 KiB (< 64 KiB BulkThreshold, > 8 KiB MaxFrame)
	if err := os.WriteFile(filepath.Join(dir, "tenk.txt"), payload, 0o644); err != nil {
		t.Fatal(err)
	}

	const smallMaxFrame = 8192

	t.Run("server_read", func(t *testing.T) {
		srv, err := server.New(server.Options{
			Root:         dir,
			WorkspaceID:  "ws-frame-read",
			PingInterval: -1,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		c1, c2 := net.Pipe()
		srvDone := make(chan error, 1)
		go func() {
			srvDone <- srv.ServeStream(ctx, c2)
		}()

		peer, err := wire.NewPeer(ctx, c1, nil, wire.PeerOptions{
			Peer:         "small-frame-client",
			MaxFrame:     smallMaxFrame,
			PingInterval: -1,
		})
		if err != nil {
			t.Fatalf("NewPeer: %v", err)
		}
		defer func() {
			_ = peer.Close()
			<-srvDone
		}()

		if got := peer.MaxFrame(); got != smallMaxFrame {
			t.Fatalf("negotiated MaxFrame = %d, want %d", got, smallMaxFrame)
		}

		var resp remote.ReadResp
		bulk, err := peer.CallBulkIn(ctx, remote.OpFSRead, remote.PathReq{Path: "tenk.txt"}, &resp)
		if err != nil {
			t.Fatalf("OpFSRead of %d-byte file over MaxFrame=%d failed (expected bulk streaming): %v", len(payload), smallMaxFrame, err)
		}
		if resp.FSErr != nil {
			t.Fatalf("OpFSRead FSErr: %v", resp.FSErr.ToError())
		}
		got := resp.Data
		if resp.Bulk {
			got = bulk
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("read %d bytes, want %d", len(got), len(payload))
		}
	})

	t.Run("client_replace", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		var received []byte
		srvHandler := huntA3PeerHandler(func(ctx context.Context, req *wire.Request) (any, error) {
			switch req.Op {
			case remote.OpFSReplace:
				var r remote.ReplaceReq
				if err := req.Decode(&r); err != nil {
					return nil, err
				}
				if r.Bulk {
					b, err := req.ReadBulk(ctx)
					if err != nil {
						return nil, err
					}
					received = b
				} else {
					received = r.Data
				}
				h := sha256.Sum256(received)
				return remote.ReplaceResp{
					Result: remote.WireResult{
						How: uint8(filestore.Created),
						Now: remote.WireIdentity{
							Exists: true,
							Size:   int64(len(received)),
							Hash:   remote.EncodeHash(h),
							Hashed: true,
							Kind:   uint8(filestore.Regular),
						},
					},
				}, nil
			default:
				return nil, wire.Errorf(wire.CodeUnsupported, "unexpected op %q", req.Op)
			}
		})

		srvPeerDone := make(chan struct{})
		rc, err := remote.NewClient(ctx, remote.ClientOptions{
			Root:      "/remote/repo",
			Workspace: wire.Workspace{ID: "ws-frame-replace"},
			Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
				c1, c2 := net.Pipe()
				go func() {
					defer close(srvPeerDone)
					sp, err := wire.NewPeer(dctx, c2, srvHandler, wire.PeerOptions{
						Peer:         "small-frame-server",
						Workspace:    wire.Workspace{ID: "ws-frame-replace"},
						MaxFrame:     smallMaxFrame,
						PingInterval: -1,
					})
					if err != nil {
						_ = c2.Close()
						return
					}
					<-sp.Done()
				}()
				return c1, nil
			},
			PingInterval: -1,
			BackoffMin:   5 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		defer func() {
			_ = rc.Close()
			<-srvPeerDone
		}()
		if err := rc.WaitConnected(ctx); err != nil {
			t.Fatalf("WaitConnected: %v", err)
		}

		h := sha256.Sum256(payload)
		_, err = rc.Store().Replace(ctx, "tenk.txt", filestore.Expect{Absent: true}, h, payload, filestore.Options{})
		if err != nil {
			t.Fatalf("Store.Replace of %d-byte file over MaxFrame=%d failed (expected bulk streaming): %v", len(payload), smallMaxFrame, err)
		}
		if !bytes.Equal(received, payload) {
			t.Fatalf("server received %d bytes, want %d", len(received), len(payload))
		}
	})
}

// BIG: remote/remote.go toRel runs lexical path.Clean before sending the path
// to the server, collapsing "inner/../secret.txt" to "secret.txt". When
// "inner" is a symlink pointing outside the workspace (e.g. /outside/sub),
// POSIX resolution traverses the symlink before ".." and escapes the root,
// which server.confine intentionally refuses with wire.ErrOutside. Because
// toRel strips "inner/.." lexically, Store.Read silently reads repo/secret.txt
// (the wrong file) instead of returning wire.ErrOutside.
func TestZZHuntA3ClientToRelDoesNotCollapseSymlinkDotDot(t *testing.T) {
	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(realTmp, "repo")
	outsideSub := filepath.Join(realTmp, "outside", "sub")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideSub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "secret.txt"), []byte("inside-repo-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realTmp, "outside", "secret.txt"), []byte("outside-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSub, filepath.Join(repo, "inner")); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-dotdot",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/repo",
		Workspace: wire.Workspace{ID: "ws-dotdot"},
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(dctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	data, _, err := rc.Store().Read(ctx, "inner/../secret.txt")
	if !errors.Is(err, wire.ErrOutside) {
		t.Fatalf("Store.Read(\"inner/../secret.txt\") = (%q, %v), want wire.ErrOutside", string(data), err)
	}
}
