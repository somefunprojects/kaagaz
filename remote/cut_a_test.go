package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestCutARemoteReviewSubdirConfinementFactsAndMoved(t *testing.T) {
	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(realTmp, "repo")
	sub := filepath.Join(repo, "sub")
	outside := filepath.Join(repo, "secret")
	if err := os.MkdirAll(filepath.Join(sub, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}

	runGitHuntA3(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(sub, "app.go"), []byte("package sub\nfunc V() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "keys.txt"), []byte("OLD_OUTSIDE_SECRET\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitHuntA3(t, repo, "add", ".")
	runGitHuntA3(t, repo, "commit", "-q", "-m", "initial")

	// Modify + stage outside file, modify inside file, add nested inside file.
	if err := os.WriteFile(filepath.Join(outside, "keys.txt"), []byte("NEW_OUTSIDE_SECRET\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitHuntA3(t, repo, "add", "secret/keys.txt")
	if err := os.WriteFile(filepath.Join(sub, "app.go"), []byte("package sub\nfunc V() int { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "nested", "extra.go"), []byte("package nested\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         sub,
		WorkspaceID:  "ws-cuta-sub-review",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/sub",
		Workspace: wire.Workspace{ID: "ws-cuta-sub-review"},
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
	defer rc.Close()

	cs, facts, err := rc.LoadReview(ctx, "", changeset.Options{})
	if err != nil {
		t.Fatalf("LoadReview: %v", err)
	}

	seen := map[string]bool{}
	for _, f := range cs.Files {
		p := f.Path()
		seen[p] = true
		if strings.Contains(p, "secret") || strings.Contains(p, "sub/") {
			t.Fatalf("unexpected non-confined path %q in cs.Files", p)
		}
	}
	if !seen["app.go"] || !seen["nested/extra.go"] {
		t.Fatalf("expected app.go and nested/extra.go, got %v", seen)
	}

	if facts == nil {
		t.Fatal("expected non-nil Facts")
	}
	if tr, known := facts.Tracked("app.go"); !known || !tr {
		t.Fatalf("expected facts.Tracked(app.go) = (true, true), got (%v, %v)", tr, known)
	}
	for _, p := range facts.Uncommitted {
		if strings.Contains(p, "secret") || strings.Contains(p, "sub/") {
			t.Fatalf("Facts.Uncommitted leaked outside/unstripped path %q (all=%v)", p, facts.Uncommitted)
		}
	}
	for _, prob := range facts.Problems {
		if strings.Contains(prob, "secret") || strings.Contains(prob, "keys.txt") {
			t.Fatalf("Facts.Problems leaked outside path: %q", prob)
		}
	}

	// Modifying a file outside Server.Root must NOT make ReviewMoved report an outside path.
	if err := os.WriteFile(filepath.Join(outside, "keys.txt"), []byte("MUTATED_OUTSIDE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	moved, err := rc.ReviewMoved(ctx, cs)
	if err != nil {
		t.Fatalf("ReviewMoved after outside edit: %v", err)
	}
	if moved != "" {
		t.Fatalf("ReviewMoved after outside-root edit = %q, want \"\"", moved)
	}

	// Modifying a file inside Server.Root reports the subdir-relative path.
	if err := os.WriteFile(filepath.Join(sub, "app.go"), []byte("package sub\nfunc V() int { return 3 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	moved, err = rc.ReviewMoved(ctx, cs)
	if err != nil {
		t.Fatalf("ReviewMoved after inside edit: %v", err)
	}
	if moved != "app.go" {
		t.Fatalf("ReviewMoved after inside edit = %q, want \"app.go\"", moved)
	}
}

func TestCutAClientToRelAllCallersSymlinkDotDot(t *testing.T) {
	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(realTmp, "repo")
	realDir := filepath.Join(repo, "realdir")
	outsideSub := filepath.Join(realTmp, "outside", "sub")
	for _, d := range []string{realDir, outsideSub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "secret.txt"), []byte("inside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realTmp, "outside", "secret.txt"), []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSub, filepath.Join(repo, "inner")); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-cuta-torel",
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
		Workspace: wire.Workspace{ID: "ws-cuta-torel"},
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
	defer rc.Close()
	if err := rc.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	st := rc.Store()
	for _, p := range []string{"inner/../secret.txt", "/remote/repo/inner/../secret.txt"} {
		if _, err := st.Stat(ctx, p); !errors.Is(err, wire.ErrOutside) {
			t.Fatalf("Stat(%q) = %v, want wire.ErrOutside", p, err)
		}
		if _, _, err := st.Read(ctx, p); !errors.Is(err, wire.ErrOutside) {
			t.Fatalf("Read(%q) = %v, want wire.ErrOutside", p, err)
		}
		payload := []byte("overwrite\n")
		if _, err := st.Replace(ctx, p, filestore.Expect{Absent: true}, sha256.Sum256(payload), payload, filestore.Options{}); !errors.Is(err, wire.ErrOutside) {
			t.Fatalf("Replace(%q) = %v, want wire.ErrOutside", p, err)
		}
		if err := st.RemoveLeftovers(ctx, p); !errors.Is(err, wire.ErrOutside) {
			t.Fatalf("RemoveLeftovers(%q) = %v, want wire.ErrOutside", p, err)
		}
		if cancelWatch, err := st.Watch(p, func(filestore.Identity) {}); !errors.Is(err, wire.ErrOutside) {
			if cancelWatch != nil {
				cancelWatch()
			}
			t.Fatalf("Watch(%q) = %v, want wire.ErrOutside", p, err)
		}
	}
	for _, d := range []string{"inner/..", "/remote/repo/inner/.."} {
		if _, err := rc.ReadDir(ctx, d); !errors.Is(err, wire.ErrOutside) {
			t.Fatalf("ReadDir(%q) = %v, want wire.ErrOutside", d, err)
		}
	}

	// Genuine non-symlink directory traversal inside repo still resolves cleanly.
	for _, p := range []string{"realdir/../secret.txt", "/remote/repo/realdir/../secret.txt"} {
		got, _, err := st.Read(ctx, p)
		if err != nil || string(got) != "inside\n" {
			t.Fatalf("Read(%q) = (%q, %v), want (\"inside\\n\", nil)", p, string(got), err)
		}
	}
}

func TestCutAReadDirStreamsBulkOverSmallMaxFrame(t *testing.T) {
	dir := t.TempDir()
	for i := range 120 {
		name := fmt.Sprintf("entry_%03d_with_a_long_filename.txt", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	srv, err := server.New(server.Options{
		Root:         dir,
		WorkspaceID:  "ws-cuta-list-frame",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Negotiate a 2048-byte MaxFrame via a wrapper peer on the server side.
	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/dir",
		Workspace: wire.Workspace{ID: "ws-cuta-list-frame"},
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() {
				// Use a small MaxFrame peer by calling server's OpFSList directly
				// via a small-frame wire.Peer forwarding to srv.
				c3, c4 := net.Pipe()
				go func() { _ = srv.ServeStream(dctx, c4) }()
				p, perr := wire.NewPeer(dctx, c3, nil, wire.PeerOptions{
					Peer:         "fwd-client",
					MaxFrame:     2048,
					PingInterval: -1,
				})
				if perr != nil {
					_ = c2.Close()
					return
				}
				defer p.Close()
				sp, serr := wire.NewPeer(dctx, c2, huntA3PeerHandler(func(rctx context.Context, req *wire.Request) (any, error) {
					var arg remote.PathReq
					if err := req.Decode(&arg); err != nil {
						return nil, err
					}
					var resp remote.ListResp
					bulk, err := p.CallBulkIn(rctx, req.Op, arg, &resp)
					if err != nil {
						return nil, err
					}
					if resp.Bulk {
						if err := req.WriteBulk(rctx, bulk); err != nil {
							return nil, err
						}
					}
					return resp, nil
				}), wire.PeerOptions{
					Peer:         "small-frame-list-srv",
					Workspace:    wire.Workspace{ID: "ws-cuta-list-frame"},
					MaxFrame:     2048,
					PingInterval: -1,
				})
				if serr != nil {
					_ = c2.Close()
					return
				}
				<-sp.Done()
			}()
			return c1, nil
		},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	entries, err := rc.ReadDir(ctx, "")
	if err != nil {
		t.Fatalf("ReadDir over 2048-byte MaxFrame failed: %v", err)
	}
	if len(entries) != 120 {
		t.Fatalf("ReadDir returned %d entries, want 120", len(entries))
	}
}

func TestCutAOverlayOmittedEmitsNoteUnfedAndLargeMarksStale(t *testing.T) {
	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(realTmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/omitted\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "target.go"), []byte("package omitted\n\nfunc Target() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-cuta-omitted",
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/repo",
		Workspace: wire.Workspace{ID: "ws-cuta-omitted"},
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
	defer rc.Close()

	// Large:true stub for target.go must BOTH emit NoteUnfed AND mark target.go Stale:true.
	rc.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{
			Path:  "target.go",
			Rev:   3,
			Large: true,
		}}
	})

	res, err := rc.Def(ctx, wire.SymbolRequest{Name: "Target"})
	if err != nil {
		t.Fatalf("Def: %v", err)
	}
	var sawStale, sawUnfed bool
	for _, g := range res.Groups {
		for _, h := range g.Hits {
			if h.Path == "target.go" && h.Stale {
				sawStale = true
			}
		}
	}
	for _, n := range res.Notes {
		if strings.Contains(n, lookup.NoteUnfed) {
			sawUnfed = true
		}
	}
	if !sawStale || !sawUnfed {
		t.Fatalf("expected Stale=true and NoteUnfed for Large stub, got sawStale=%v sawUnfed=%v notes=%v groups=%+v",
			sawStale, sawUnfed, res.Notes, res.Groups)
	}

	// Verify Replace with long path near MaxFrame boundary streams cleanly via bulk.
	longName := strings.Repeat("a", 200) + ".txt"
	body := bytes.Repeat([]byte("z"), 4000)
	if _, err := rc.Store().Replace(ctx, longName, filestore.Expect{Absent: true}, sha256.Sum256(body), body, filestore.Options{}); err != nil {
		t.Fatalf("Replace longName: %v", err)
	}
}
