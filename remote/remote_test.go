package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

func startPipeServer(t *testing.T, srv *server.Server) (remote.Dialer, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	var conns []net.Conn
	var wg sync.WaitGroup

	dial := func(dctx context.Context) (io.ReadWriteCloser, error) {
		if ctx.Err() != nil {
			return nil, remote.ErrGone
		}
		c1, c2 := net.Pipe()
		mu.Lock()
		conns = append(conns, c1, c2)
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = srv.ServeStream(ctx, c2)
		}()
		return c1, nil
	}
	stop := func() {
		cancel()
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		wg.Wait()
	}
	return dial, stop
}

func TestRemoteFileLifecycleInlineAndBulk(t *testing.T) {
	root := t.TempDir()
	srv, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-1",
		Machine:      "mach-1",
		PollInterval: 30 * time.Millisecond,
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

	st := client.Store()

	// 1. Missing file reads as Exists=false, no error.
	pSmall := filepath.Join(root, "small.txt")
	data, id, err := st.Read(ctx, pSmall)
	if err != nil {
		t.Fatalf("Read missing: %v", err)
	}
	if id.Exists || len(data) != 0 {
		t.Fatalf("expected missing file, got exists=%v len=%d", id.Exists, len(data))
	}

	// 2. Create small file (inline <= 64 KiB).
	small1 := []byte("hello remote world\n")
	hSmall1 := sha256.Sum256(small1)
	res, err := st.Replace(ctx, pSmall, filestore.Expect{Absent: true}, hSmall1, small1, filestore.Options{})
	if err != nil {
		t.Fatalf("Replace create small: %v", err)
	}
	if res.How != filestore.Created || !res.Now.Exists || res.Now.Hash != hSmall1 {
		t.Fatalf("unexpected Replace result: %+v", res)
	}

	got, gotID, err := st.Read(ctx, pSmall)
	if err != nil || !bytes.Equal(got, small1) || gotID.Hash != hSmall1 {
		t.Fatalf("Read small: err=%v eq=%v hashMatch=%v", err, bytes.Equal(got, small1), gotID.Hash == hSmall1)
	}
	statID, err := st.Stat(ctx, pSmall)
	if err != nil || !statID.Exists || statID.Size != int64(len(small1)) {
		t.Fatalf("Stat small: err=%v id=%+v", err, statID)
	}

	// 3. Large bulk file (> 64 KiB, 256 KiB).
	pBulk := filepath.Join(root, "large.bin")
	large := bytes.Repeat([]byte("0123456789abcdef"), (256<<10)/16)
	hLarge := sha256.Sum256(large)
	res, err = st.Replace(ctx, pBulk, filestore.Expect{Absent: true}, hLarge, large, filestore.Options{})
	if err != nil {
		t.Fatalf("Replace bulk: %v", err)
	}
	if res.Now.Size != int64(len(large)) || res.Now.Hash != hLarge {
		t.Fatalf("unexpected bulk Replace result: %+v", res)
	}
	gotLarge, gotLargeID, err := st.Read(ctx, pBulk)
	if err != nil || !bytes.Equal(gotLarge, large) || gotLargeID.Hash != hLarge {
		t.Fatalf("Read bulk: err=%v len=%d hashMatch=%v", err, len(gotLarge), gotLargeID.Hash == hLarge)
	}

	// 4. Typed filestore errors survive the wire intact.
	// 4a. ErrChanged with Now.
	wrongHash := sha256.Sum256([]byte("wrong"))
	small2 := []byte("updated\n")
	_, err = st.Replace(ctx, pSmall, filestore.Expect{Hash: wrongHash}, sha256.Sum256(small2), small2, filestore.Options{})
	if !errors.Is(err, filestore.ErrChanged) {
		t.Fatalf("expected ErrChanged, got %v", err)
	}
	var ce *filestore.ChangedError
	if !errors.As(err, &ce) || !ce.Now.Exists || ce.Now.Hash != hSmall1 {
		t.Fatalf("expected ChangedError with Now.Hash=hSmall1, got %+v", ce)
	}

	// 4b. ErrContentMismatch.
	_, err = st.Replace(ctx, pSmall, filestore.Expect{Hash: hSmall1}, wrongHash, small2, filestore.Options{})
	if !errors.Is(err, filestore.ErrContentMismatch) {
		t.Fatalf("expected ErrContentMismatch, got %v", err)
	}

	// 4c. ErrNotRegular on a directory.
	subDir := filepath.Join(root, "adir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err = st.Read(ctx, subDir)
	if !errors.Is(err, filestore.ErrNotRegular) {
		t.Fatalf("expected ErrNotRegular on dir, got %v", err)
	}
	var re *filestore.RefusedError
	if !errors.As(err, &re) {
		t.Fatalf("expected RefusedError, got %T %v", err, err)
	}

	// 4d. ErrNeedsOverwrite on a hard-linked file, then Overwrite:true succeeds.
	pLinked := filepath.Join(root, "linked.txt")
	if err := os.WriteFile(pLinked, []byte("linkdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(pLinked, filepath.Join(root, "linked_hard.txt")); err != nil {
		t.Fatal(err)
	}
	hOldLink := sha256.Sum256([]byte("linkdata"))
	newLink := []byte("linkdata-v2")
	hNewLink := sha256.Sum256(newLink)
	_, err = st.Replace(ctx, pLinked, filestore.Expect{Hash: hOldLink}, hNewLink, newLink, filestore.Options{})
	if !errors.Is(err, filestore.ErrNeedsOverwrite) {
		t.Fatalf("expected ErrNeedsOverwrite, got %v", err)
	}
	res, err = st.Replace(ctx, pLinked, filestore.Expect{Hash: hOldLink}, hNewLink, newLink, filestore.Options{Overwrite: true})
	if err != nil || res.How != filestore.Overwritten {
		t.Fatalf("expected Overwritten, got res=%+v err=%v", res, err)
	}

	// 4e. ErrReadOnly on 0o444 file (skip if root user).
	if os.Geteuid() != 0 {
		pRO := filepath.Join(root, "ro.txt")
		if err := os.WriteFile(pRO, []byte("ro"), 0o444); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(pRO, 0o644)
		_, err = st.Replace(ctx, pRO, filestore.Expect{Hash: sha256.Sum256([]byte("ro"))}, sha256.Sum256([]byte("rw")), []byte("rw"), filestore.Options{})
		if !errors.Is(err, filestore.ErrReadOnly) {
			t.Fatalf("expected ErrReadOnly, got %v", err)
		}
	}

	// 5. RemoveLeftovers removes .dtsave-<name16>-* files.
	nameHash := sha256.Sum256([]byte("small.txt"))
	leftover := filepath.Join(root, ".dtsave-"+hex.EncodeToString(nameHash[:8])+"-deadbeef")
	if err := os.WriteFile(leftover, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveLeftovers(ctx, pSmall); err != nil {
		t.Fatalf("RemoveLeftovers: %v", err)
	}
	if _, err := os.Stat(leftover); !os.IsNotExist(err) {
		t.Fatalf("expected leftover to be removed, stat err=%v", err)
	}

	// 6. List (ReadDir): dirs first, .git omitted, symlinks marked.
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(subDir, filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	entries, err := client.ReadDir(ctx, root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	seenGit := false
	seenLinkDir := false
	sawFile := false
	for _, e := range entries {
		if e.Name == ".git" {
			seenGit = true
		}
		if e.Name == "linkdir" {
			seenLinkDir = true
			if !e.Dir || !e.Symlink {
				t.Fatalf("linkdir should be Dir=true Symlink=true, got %+v", e)
			}
		}
		if !e.Dir {
			sawFile = true
		} else if sawFile {
			t.Fatalf("directories must come before files: %+v", entries)
		}
	}
	if seenGit {
		t.Fatalf(".git must be omitted from ReadDir")
	}
	if !seenLinkDir {
		t.Fatalf("expected linkdir in ReadDir: %+v", entries)
	}
}

// cutStore wraps filestore.Local to cut the active connection mid-Replace,
// either AFTER the write lands on disk (cutAfter=true) or BEFORE (cutAfter=false).
type cutStore struct {
	filestore.Local
	cutAfter bool
	armed    atomic.Bool
	onCut    func()
}

func (s *cutStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if s.armed.CompareAndSwap(true, false) {
		if !s.cutAfter {
			s.onCut()
			<-ctx.Done()
			return filestore.Result{}, ctx.Err()
		}
		res, err := s.Local.Replace(ctx, name, expect, newHash, content, opt)
		s.onCut()
		return res, err
	}
	return s.Local.Replace(ctx, name, expect, newHash, content, opt)
}

func TestRemoteDisconnectMidReplaceReconcilesInDoubt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cutAfter bool
	}{
		{"landed_before_cut", true},
		{"not_landed_before_cut", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			p := filepath.Join(root, "doc.go")
			if err := os.WriteFile(p, []byte("line1\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			var curConnMu sync.Mutex
			var curServerConn net.Conn
			allowReconnect := make(chan struct{})

			cs := &cutStore{
				Local:    filestore.Local{Poll: 30 * time.Millisecond},
				cutAfter: tc.cutAfter,
				onCut: func() {
					curConnMu.Lock()
					c := curServerConn
					curConnMu.Unlock()
					if c != nil {
						_ = c.Close()
					}
				},
			}
			srv, err := server.New(server.Options{
				Root:         root,
				Store:        cs,
				PollInterval: 30 * time.Millisecond,
				PingInterval: -1,
			})
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			var dials atomic.Int32
			dial := func(dctx context.Context) (io.ReadWriteCloser, error) {
				n := dials.Add(1)
				if n > 1 {
					select {
					case <-allowReconnect:
					case <-dctx.Done():
						return nil, dctx.Err()
					}
				}
				c1, c2 := net.Pipe()
				curConnMu.Lock()
				curServerConn = c2
				curConnMu.Unlock()
				go func() {
					_ = srv.ServeStream(ctx, c2)
				}()
				return c1, nil
			}

			client, err := remote.NewClient(ctx, remote.ClientOptions{
				Root:         root,
				Dial:         dial,
				BackoffMin:   20 * time.Millisecond,
				BackoffMax:   50 * time.Millisecond,
				PingInterval: -1,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()

			if err := client.WaitConnected(ctx); err != nil {
				t.Fatal(err)
			}

			doc, err := view.OpenDocument(ctx, client.Store(), p, buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()

			// Edit the document.
			snap := doc.Buf.Snapshot()
			ch, err := change.New(snap.Text().Len(), change.Replace{Start: snap.Text().Len(), End: snap.Text().Len(), Text: "line2\n"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: ch}); err != nil {
				t.Fatal(err)
			}

			// Arm the mid-Replace cut and save.
			cs.armed.Store(true)
			doc.Save(false)
			doc.WaitSave()

			if !doc.InDoubt() {
				t.Fatalf("expected doc.InDoubt() == true after link drop mid-Replace")
			}

			// Allow reconnect; client resubscribes and triggers CheckDisk.
			close(allowReconnect)

			deadline := time.Now().Add(3 * time.Second)
			if tc.cutAfter {
				// Write landed: reconnect reconciliation must recognize own save and clear InDoubt.
				for time.Now().Before(deadline) {
					if !doc.InDoubt() && !doc.Modified() {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if doc.InDoubt() {
					t.Fatalf("expected InDoubt to clear after reconnect when write landed")
				}
				if doc.Modified() {
					t.Fatalf("expected Modified()==false after recognizing own save")
				}
				if got := doc.Buf.Snapshot().Text().String(); got != "line1\nline2\n" {
					t.Fatalf("unexpected buffer text (duplication?): %q", got)
				}
			} else {
				// Write did NOT land: wait for reconnect, then verify doc keeps edits and next save succeeds.
				for time.Now().Before(deadline) {
					if client.Status().State == remote.StateConnected && dials.Load() >= 2 {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if client.Status().State != remote.StateConnected {
					t.Fatalf("expected client to reconnect")
				}
				if got := doc.Buf.Snapshot().Text().String(); got != "line1\nline2\n" {
					t.Fatalf("expected edits preserved, got %q", got)
				}
				doc.Save(false)
				doc.WaitSave()
				if doc.InDoubt() || doc.Modified() {
					t.Fatalf("expected retry save to succeed and clear InDoubt/Modified (inDoubt=%v mod=%v)", doc.InDoubt(), doc.Modified())
				}
			}
		})
	}
}

func TestRemoteErrGoneAndFastFail(t *testing.T) {
	loadbudget.Watch(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var dials atomic.Int32
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/work/gone",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			dials.Add(1)
			return nil, remote.ErrGone
		},
		BackoffMin:   10 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if err := client.WaitConnected(ctx); !errors.Is(err, remote.ErrGone) {
		t.Fatalf("expected ErrGone from WaitConnected, got %v", err)
	}
	st := client.Status()
	if st.State != remote.StateGone || st.StatusLine() != "Remote workspace unavailable" {
		t.Fatalf("unexpected status: %+v line=%q", st, st.StatusLine())
	}

	// Ensure reconnect stopped permanently.
	time.Sleep(60 * time.Millisecond)
	if got := dials.Load(); got != 1 {
		t.Fatalf("expected dial to stop after ErrGone, got %d dials", got)
	}

	// All store ops fail promptly (never hang).
	store := client.Store()
	start := time.Now()
	if _, _, err := store.Read(ctx, "/work/gone/a.go"); !errors.Is(err, remote.ErrGone) {
		t.Fatalf("Read expected ErrGone, got %v", err)
	}
	if _, err := store.Stat(ctx, "/work/gone/a.go"); !errors.Is(err, remote.ErrGone) {
		t.Fatalf("Stat expected ErrGone, got %v", err)
	}
	h := sha256.Sum256([]byte("x"))
	if _, err := store.Replace(ctx, "/work/gone/a.go", filestore.Expect{Absent: true}, h, []byte("x"), filestore.Options{}); !errors.Is(err, remote.ErrGone) {
		t.Fatalf("Replace expected ErrGone, got %v", err)
	}
	if _, err := client.ReadDir(ctx, "/work/gone"); !errors.Is(err, remote.ErrGone) {
		t.Fatalf("ReadDir expected ErrGone, got %v", err)
	}
	if time.Since(start) > loadbudget.Budget(500*time.Millisecond) {
		t.Fatalf("disconnected calls took too long: %v", time.Since(start))
	}
}

// mockTwoClock implements remote.Clock with independently controllable wall and
// monotonic clocks for deterministic sleep detection tests.
type mockTwoClock struct {
	mu   sync.Mutex
	wall time.Time
	mono time.Duration
}

func (m *mockTwoClock) WallNow() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.wall
}

func (m *mockTwoClock) MonoNow() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mono
}

func (m *mockTwoClock) NewTimer(d time.Duration) wire.PeerTimer {
	return stdTimer{time.NewTimer(d)}
}

func (m *mockTwoClock) advance(wallDelta, monoDelta time.Duration) {
	m.mu.Lock()
	m.wall = m.wall.Add(wallDelta)
	m.mono += monoDelta
	m.mu.Unlock()
}

type stdTimer struct{ t *time.Timer }

func (s stdTimer) C() <-chan time.Time { return s.t.C }
func (s stdTimer) Stop() bool          { return s.t.Stop() }

func TestRemoteTwoClockSleepDetection(t *testing.T) {
	root := t.TempDir()
	srv, err := server.New(server.Options{
		Root:         root,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	dialBase, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var dials atomic.Int32
	reconnected := make(chan struct{}, 1)
	var sawReconnecting atomic.Bool
	var lastHeardLine atomic.Value

	clk := &mockTwoClock{
		wall: time.Date(2026, 11, 25, 14, 5, 0, 0, time.UTC),
		mono: time.Second,
	}

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: root,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			dials.Add(1)
			return dialBase(dctx)
		},
		Clock:              clk,
		SleepCheckInterval: 20 * time.Millisecond,
		SleepThreshold:     5 * time.Second,
		PingInterval:       -1,
		OnState: func(st remote.LinkStatus) {
			if st.State == remote.StateReconnecting {
				sawReconnecting.Store(true)
				lastHeardLine.Store(st.StatusLine())
			}
		},
		OnReconnect: func() {
			select {
			case reconnected <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Simulate machine sleep: wall clock advances 6s while monotonic advances 100ms.
	clk.advance(6*time.Second, 100*time.Millisecond)

	select {
	case <-reconnected:
	case <-time.After(3 * time.Second):
		t.Fatalf("expected sleep detection to trigger reconnect; dials=%d status=%+v", dials.Load(), client.Status())
	}
	if !sawReconnecting.Load() {
		t.Fatalf("expected StateReconnecting transition on sleep")
	}
	line, _ := lastHeardLine.Load().(string)
	if !strings.Contains(line, "Reconnecting (last seen 14:05)") {
		t.Fatalf("expected status line with pre-sleep last heard 14:05, got %q", line)
	}
	if dials.Load() < 2 {
		t.Fatalf("expected at least 2 dials, got %d", dials.Load())
	}
}

func TestRemoteWatcherSymlinkAndRacyRule(t *testing.T) {
	root := t.TempDir()
	t1 := filepath.Join(root, "target1.txt")
	t2 := filepath.Join(root, "target2.txt")
	if err := os.WriteFile(t1, []byte("aaaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(t2, []byte("bbbb"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "sym.txt")
	if err := os.Symlink("target1.txt", link); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         root,
		PollInterval: 20 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	dial, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// 1. Symlink target rewrite fires fs.note.
	symNoted := make(chan filestore.Identity, 4)
	unwatchSym, err := client.Store().Watch(link, func(id filestore.Identity) {
		select {
		case symNoted <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unwatchSym()

	// Rewrite symlink target atomically to target2.txt.
	tmpLink := filepath.Join(root, "sym.tmp")
	if err := os.Symlink("target2.txt", tmpLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpLink, link); err != nil {
		t.Fatal(err)
	}
	select {
	case <-symNoted:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected fs.note when symlink target was rewritten")
	}

	// 2. Same-size rewrite within 2s racy window (even on a >1 MiB file) hashes and fires fs.note.
	big := filepath.Join(root, "big.bin")
	buf := bytes.Repeat([]byte("A"), (1<<20)+1024)
	if err := os.WriteFile(big, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	fiBefore, err := os.Stat(big)
	if err != nil {
		t.Fatal(err)
	}

	bigNoted := make(chan filestore.Identity, 4)
	unwatchBig, err := client.Store().Watch(big, func(id filestore.Identity) {
		select {
		case bigNoted <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unwatchBig()

	// Rewrite same size with different content AND restore exact mtime (within 2s racy window).
	buf[0] = 'Z'
	if err := os.WriteFile(big, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(big, fiBefore.ModTime(), fiBefore.ModTime())

	select {
	case <-bigNoted:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected fs.note for same-size rewrite within 2s racy window")
	}
}

func TestRemotePathConfinementAndMacOSSymlinkRoot(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "real-root")
	outside := filepath.Join(base, "outside.txt")
	if err := os.Mkdir(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realRoot, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink inside root pointing outside root.
	if err := os.Symlink(outside, filepath.Join(realRoot, "escape_link.txt")); err != nil {
		t.Fatal(err)
	}
	// Dangling symlink inside root pointing outside root.
	if err := os.Symlink(filepath.Join(base, "nonexistent_outside.txt"), filepath.Join(realRoot, "dangling_escape.txt")); err != nil {
		t.Fatal(err)
	}
	// Alias symlink to realRoot (mirrors macOS /var -> /private/var).
	aliasRoot := filepath.Join(base, "alias-root")
	if err := os.Symlink(realRoot, aliasRoot); err != nil {
		t.Fatal(err)
	}

	// Start server using aliasRoot (symlinked root).
	srv, err := server.New(server.Options{
		Root:         aliasRoot,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	dial, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         aliasRoot,
		Dial:         dial,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	st := client.Store()

	// Valid file via aliasRoot succeeds.
	data, _, err := st.Read(ctx, filepath.Join(aliasRoot, "ok.txt"))
	if err != nil || string(data) != "ok" {
		t.Fatalf("Read ok.txt via aliasRoot: data=%q err=%v", data, err)
	}
	// Valid file via canonical spelling directly on server peer also succeeds.
	var resp remote.ReadResp
	if _, err := client.Peer().CallBulkIn(ctx, remote.OpFSRead, remote.PathReq{Path: filepath.Join(srv.Root(), "ok.txt")}, &resp); err != nil {
		t.Fatalf("Read ok.txt via canonical root: %v", err)
	}
	if string(resp.Data) != "ok" {
		t.Fatalf("expected 'ok', got %q", resp.Data)
	}

	// On macOS, verify /var vs /private/var specifically if TempDir is under /var.
	if runtime.GOOS == "darwin" && strings.HasPrefix(aliasRoot, "/var/") {
		var r2 remote.ReadResp
		privPath := "/private" + filepath.Join(aliasRoot, "ok.txt")
		if _, err := client.Peer().CallBulkIn(ctx, remote.OpFSRead, remote.PathReq{Path: privPath}, &r2); err != nil {
			t.Fatalf("macOS /private/var spelling failed: %v", err)
		}
	}

	// ../ escape rejected with wire.ErrOutside.
	if _, _, err := st.Read(ctx, "../outside.txt"); !errors.Is(err, wire.ErrOutside) {
		t.Fatalf("expected wire.ErrOutside for ../escape, got %v", err)
	}
	// Bypass client to test server-side ../ rejection directly.
	if _, err := client.Peer().CallBulkIn(ctx, remote.OpFSRead, remote.PathReq{Path: "../outside.txt"}, &resp); !errors.Is(err, wire.ErrOutside) {
		t.Fatalf("expected server wire.ErrOutside for ../escape, got %v", err)
	}

	// Symlink escape rejected with wire.ErrOutside.
	if _, _, err := st.Read(ctx, filepath.Join(aliasRoot, "escape_link.txt")); !errors.Is(err, wire.ErrOutside) {
		t.Fatalf("expected wire.ErrOutside for symlink escape, got %v", err)
	}

	// Dangling symlink escape rejected with wire.ErrOutside.
	h := sha256.Sum256([]byte("pwn"))
	if _, err := st.Replace(ctx, filepath.Join(aliasRoot, "dangling_escape.txt"), filestore.Expect{Absent: true}, h, []byte("pwn"), filestore.Options{}); !errors.Is(err, wire.ErrOutside) {
		t.Fatalf("expected wire.ErrOutside for dangling symlink escape, got %v", err)
	}
}

func TestRemoteMachineChangeOnReconnect(t *testing.T) {
	root := t.TempDir()
	srv1, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-f1",
		Machine:      "vm-old",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv2, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-f1",
		Machine:      "vm-new",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var dials atomic.Int32
	var firstConnMu sync.Mutex
	var firstServerConn net.Conn

	dial := func(dctx context.Context) (io.ReadWriteCloser, error) {
		c1, c2 := net.Pipe()
		if dials.Add(1) == 1 {
			firstConnMu.Lock()
			firstServerConn = c2
			firstConnMu.Unlock()
			go func() { _ = srv1.ServeStream(ctx, c2) }()
		} else {
			go func() { _ = srv2.ServeStream(ctx, c2) }()
		}
		return c1, nil
	}

	machineChangedCh := make(chan [2]string, 1)
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Dial:         dial,
		BackoffMin:   20 * time.Millisecond,
		PingInterval: -1,
		OnMachineChanged: func(oldM, newM string) {
			machineChangedCh <- [2]string{oldM, newM}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
	if st := client.Status(); st.MachineChanged || st.Workspace.Machine != "vm-old" {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// Drop first server connection; client reconnects to srv2 with new Machine.
	firstConnMu.Lock()
	_ = firstServerConn.Close()
	firstConnMu.Unlock()

	select {
	case pair := <-machineChangedCh:
		if pair != [2]string{"vm-old", "vm-new"} {
			t.Fatalf("unexpected machine change pair: %v", pair)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for OnMachineChanged")
	}

	st := client.Status()
	if !st.MachineChanged || st.Workspace.Machine != "vm-new" || st.StatusLine() == "" {
		t.Fatalf("expected MachineChanged=true and non-empty banner, got %+v line=%q", st, st.StatusLine())
	}
}

func TestRemoteServerPanicRecovery(t *testing.T) {
	root := t.TempDir()
	srv, err := server.New(server.Options{
		Root:         root,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.Register("test.panic", func(context.Context, *wire.Request) (any, error) {
		panic("boom")
	})

	dial, stop := startPipeServer(t, srv)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	var out any
	err = client.Peer().Call(ctx, "test.panic", nil, &out)
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeInternal {
		t.Fatalf("expected CodeInternal after handler panic, got %v", err)
	}
	// Subsequent calls on the same stream still succeed.
	if _, err := client.ReadDir(ctx, root); err != nil {
		t.Fatalf("ReadDir after panic failed: %v", err)
	}
}
