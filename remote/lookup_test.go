package remote_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func runGitLookup(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
}

func makeGoGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitLookup(t, dir, "init", "-b", "main")
	files := map[string]string{
		"go.mod": "module example.com/testrepo\n\ngo 1.22\n",
		"helper.go": `package testrepo

// ComputeAnswer returns the answer.
func ComputeAnswer(x int) int {
	return x + 42
}
`,
		"main.go": `package testrepo

func UseAnswer() int {
	a := ComputeAnswer(1)
	b := ComputeAnswer(2)
	return a + b
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGitLookup(t, dir, "add", ".")
	runGitLookup(t, dir, "commit", "-m", "initial")
	return dir
}

func TestLookupWireResultRoundTripAndMaxFrame(t *testing.T) {
	// 1. Lossless round-trip of AskedFed (nil, 0, >0), Outside, Disk SHA-256, and Fed (including FedMoved = -1).
	diskA := sha256.Sum256([]byte("file-a"))
	diskB := sha256.Sum256([]byte("file-b"))
	zero := int64(0)
	rev7 := int64(7)

	for _, tc := range []struct {
		name     string
		askedFed *int64
	}{
		{"nil", nil},
		{"zero", &zero},
		{"rev7", &rev7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orig := wire.LookupResult{
				Layer:    wire.LayerGopls,
				AskedFed: tc.askedFed,
				Outside:  3,
				Groups: []wire.HitGroup{
					{
						Group: "code",
						Count: 3,
						Hits: []wire.LookupHit{
							{Path: "a.go", Line: 10, Col: 5, Text: "func A()", Disk: diskA, Fed: 12},
							{Path: "b.go", Line: 20, Col: 1, Text: "func B()", Disk: diskB, Fed: lookup.FedMoved},
							{Path: "c.go", Line: 30, Col: 1, Text: "func C()"},
						},
					},
					{Group: "tests", Count: 0, Hits: []wire.LookupHit{}},
				},
			}

			// Verify stock wire.LookupResult JSON still omits AskedFed, Outside, Disk, Fed (json:"-").
			stockRaw, err := json.Marshal(orig)
			if err != nil {
				t.Fatal(err)
			}
			for _, forbidden := range []string{"AskedFed", "asked_fed", "Outside", "outside", "Disk", "disk", "Fed", "fed"} {
				if strings.Contains(string(stockRaw), `"`+forbidden+`"`) {
					t.Fatalf("stock wire.LookupResult JSON must not serialize %q: %s", forbidden, stockRaw)
				}
			}

			wrapped := remote.FromLookupResult(orig)
			raw, err := json.Marshal(wrapped)
			if err != nil {
				t.Fatal(err)
			}
			var decoded remote.LookupWireResult
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			got := decoded.ToLookupResult()

			if tc.askedFed == nil {
				if got.AskedFed != nil {
					t.Fatalf("AskedFed = %v, want nil", *got.AskedFed)
				}
			} else if got.AskedFed == nil || *got.AskedFed != *tc.askedFed {
				t.Fatalf("AskedFed = %v, want %d", got.AskedFed, *tc.askedFed)
			}
			if got.Outside != 3 {
				t.Fatalf("Outside = %d, want 3", got.Outside)
			}
			hits := got.Groups[0].Hits
			if hits[0].Disk != diskA || hits[0].Fed != 12 {
				t.Fatalf("hit[0] Disk/Fed mismatch: got (%x, %d), want (%x, 12)", hits[0].Disk, hits[0].Fed, diskA)
			}
			if hits[1].Disk != diskB || hits[1].Fed != lookup.FedMoved {
				t.Fatalf("hit[1] Disk/Fed mismatch: got (%x, %d), want (%x, %d)", hits[1].Disk, hits[1].Fed, diskB, lookup.FedMoved)
			}
			if hits[2].Disk != ([32]byte{}) || hits[2].Fed != 0 {
				t.Fatalf("hit[2] expected zero Disk/Fed, got (%x, %d)", hits[2].Disk, hits[2].Fed)
			}
		})
	}

	// 2. Small negotiated Peer.MaxFrame (4096) truncates LookupWireResult cleanly without ErrTooLarge.
	repo := t.TempDir()
	runGitLookup(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/big\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	// gopls-wait (2026-12-01): index mode refuses refs, so the many hits are
	// a name's candidates: 120 definitions, listed by the index
	sb.WriteString("package big\n\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&sb, "type T%03d struct{}\n\nfunc (T%03d) ManyRefsTarget() {} // definition number %03d with padding to grow json payload\n\n", i, i, i)
	}
	if err := os.WriteFile(filepath.Join(repo, "many.go"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitLookup(t, repo, "add", ".")
	runGitLookup(t, repo, "commit", "-m", "many refs")

	srv, err := server.New(server.Options{
		Root:         repo,
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	go func() { _ = srv.ServeStream(ctx, c2) }()

	// Negotiate MaxFrame = 4096 directly on wire.Peer to test frame fitting.
	peer, err := wire.NewPeer(ctx, c1, nil, wire.PeerOptions{
		Peer:         "small-frame-client",
		MaxFrame:     4096,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if peer.MaxFrame() != 4096 {
		t.Fatalf("negotiated MaxFrame = %d, want 4096", peer.MaxFrame())
	}

	var resp remote.LookupWireResult
	if err := peer.Call(ctx, remote.OpLookupRefs, remote.LookupSymbolReq{
		Req: wire.SymbolRequest{Name: "ManyRefsTarget"},
	}, &resp); err != nil {
		t.Fatalf("OpLookupRefs over 4096-byte frame failed: %v", err)
	}
	res := resp.ToLookupResult()
	if !res.Truncated {
		t.Fatalf("expected Truncated=true for 4096-byte frame, got %+v", res)
	}
	if len(res.Groups) == 0 || len(res.Groups[0].Hits) == 0 {
		t.Fatalf("expected at least 1 surviving hit in truncated answer, got %+v", res)
	}
	if res.Groups[0].Hits[0].Disk == ([32]byte{}) {
		t.Fatalf("expected surviving hit to preserve non-zero Disk SHA-256")
	}
}

func TestRemoteLookupDefRefsAtAndOverlays(t *testing.T) {
	repo := makeGoGitRepo(t)
	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-lookup-1",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dtL := inproc.Listen("dt-lookup-test")
	defer dtL.Close()
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/testrepo",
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

	// 1. Def by name returns helper.go with non-zero Disk SHA-256.
	defRes, err := client.Def(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("Client.Def: %v", err)
	}
	// gopls-wait (2026-12-01): index mode is search only; refs and def refuse, saying why
	refused := func(what string, r wire.LookupResult) {
		t.Helper()
		if r.Layer != "" || r.Fallback != lookup.ErrIndexOnly.Error() || len(r.Groups) == 0 || len(r.Groups[0].Hits) != 0 {
			t.Fatalf("%s in index mode: %+v", what, r)
		}
	}
	refused("Def", defRes)

	// 2. Refs by name.
	refsRes, err := client.Refs(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("Client.Refs: %v", err)
	}
	refused("Refs", refsRes)

	// 3. At(def), At(refs), At(impl) at a position in main.go.
	atDef, err := client.At(ctx, remote.LookupKindDef, "main.go", 4, 8, "ComputeAnswer")
	if err != nil {
		t.Fatalf("Client.At(def): %v", err)
	}
	refused("At(def)", atDef)
	atRefs, err := client.At(ctx, remote.LookupKindRefs, "main.go", 4, 8, "ComputeAnswer")
	if err != nil {
		t.Fatalf("Client.At(refs): %v", err)
	}
	refused("At(refs)", atRefs)
	atImpl, err := client.At(ctx, remote.LookupKindImpl, "main.go", 4, 8, "ComputeAnswer")
	if err != nil {
		t.Fatalf("Client.At(impl): %v", err)
	}
	if atImpl.Fallback == "" {
		t.Fatalf("At(impl) in index mode should report fallback, got %+v", atImpl)
	}

	// 4. Dirty Go buffer overlay marks hits in helper.go Stale (R67a) on both Client and dt!
	clearOld := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "helper.go", Rev: 5, Text: "package testrepo\n// unsaved\n"}}
	})
	clearNew := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "helper.go", Rev: 9, Text: "package testrepo\n// newer unsaved\n"}}
	})
	// Calling clearOld must NOT clobber clearNew (compare-and-clear).
	clearOld()

	dirtyDef, err := client.Def(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("Client.Def with dirty overlay: %v", err)
	}
	if len(dirtyDef.Groups) == 0 || len(dirtyDef.Groups[0].Hits) == 0 || !dirtyDef.Groups[0].Hits[0].Stale {
		t.Fatalf("expected Stale=true on hit in unsaved helper.go, got %+v", dirtyDef)
	}

	// Remote dt def over ServeDTListener also queries OpLookupUnsaved and marks helper.go Stale!
	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dtClient, err := wire.NewClient(ctx, rw, wire.Options{
		Peer:      "dt-test",
		Workspace: wire.Workspace{ID: "ws-lookup-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dtClient.Close()

	dtDef, err := dtClient.Def(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("dt Def with connected client: %v", err)
	}
	if len(dtDef.Groups) == 0 || len(dtDef.Groups[0].Hits) == 0 || !dtDef.Groups[0].Hits[0].Stale {
		t.Fatalf("expected dt Def to respect unsaved helper.go (Stale=true), got %+v", dtDef)
	}

	// 5. Large overlay records NoteUnfed without sending megabytes.
	clearLarge := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "helper.go", Rev: 10, Large: true}}
	})
	clearNew() // must not clobber clearLarge
	largeDef, err := client.Def(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("Client.Def with large overlay: %v", err)
	}
	foundUnfed := false
	for _, n := range largeDef.Notes {
		if strings.Contains(n, lookup.NoteUnfed) {
			foundUnfed = true
		}
	}
	if !foundUnfed {
		t.Fatalf("expected NoteUnfed in Notes for Large overlay, got %v", largeDef.Notes)
	}
	clearLarge()

	// 6. LookupOff refuses lookups cleanly and feeds nothing.
	if err := client.SetLookupMode(ctx, remote.LookupModeOff); err != nil {
		t.Fatalf("SetLookupMode(off): %v", err)
	}
	offDef, err := client.Def(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("Client.Def in ModeOff: %v", err)
	}
	if offDef.Fallback != lookup.NoteLookupsOff || offDef.Layer != "" {
		t.Fatalf("expected ModeOff fallback %q with empty layer, got layer=%q fallback=%q", lookup.NoteLookupsOff, offDef.Layer, offDef.Fallback)
	}

	// Switch back to index mode, close client, and verify dt Def still runs cleanly on disk when disconnected!
	if err := client.SetLookupMode(ctx, remote.LookupModeIndex); err != nil {
		t.Fatalf("SetLookupMode(index): %v", err)
	}
	_ = client.Close()

	dtDefDisk, err := dtClient.Def(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("dt Def while client disconnected: %v", err)
	}
	// gopls-wait: helper.go is no longer unsaved, so the name goes to gopls (search only here: refused),
	// not to the unsaved-definition candidate list
	if dtDefDisk.Fallback != lookup.ErrIndexOnly.Error() || len(dtDefDisk.Groups) == 0 || len(dtDefDisk.Groups[0].Hits) != 0 {
		t.Fatalf("expected the overlay gone from dt Def when client disconnected, got %+v", dtDefDisk)
	}
}

func TestRemoteLookupNonGitFolderRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plain.go"), []byte("package plain\n\nfunc Hello() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{
		Root:         dir,
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/plain",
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

	if _, err := client.Def(ctx, wire.SymbolRequest{Name: "Hello"}); !errors.Is(err, wire.ErrUnsupported) {
		t.Fatalf("non-git Def err = %v, want wire.ErrUnsupported", err)
	}
	if _, err := client.Refs(ctx, wire.SymbolRequest{Name: "Hello"}); !errors.Is(err, wire.ErrUnsupported) {
		t.Fatalf("non-git Refs err = %v, want wire.ErrUnsupported", err)
	}
	if _, err := client.At(ctx, remote.LookupKindDef, "plain.go", 3, 6, "Hello"); !errors.Is(err, wire.ErrUnsupported) {
		t.Fatalf("non-git At err = %v, want wire.ErrUnsupported", err)
	}
	// Search still works on non-git folder.
	sr, err := client.Search(ctx, wire.SearchRequest{Pattern: "Hello"})
	if err != nil || len(sr.Groups) == 0 || len(sr.Groups[0].Hits) == 0 {
		t.Fatalf("expected Search to work on non-git folder, got (%+v, %v)", sr, err)
	}
}

func TestRemoteLookupDisconnectedFailFast(t *testing.T) {
	loadbudget.Watch(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/down",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			return nil, errors.New("dial refused")
		},
		BackoffMin:   time.Hour,
		BackoffMax:   time.Hour,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// Wait briefly for initial dial to settle into StateReconnecting.
	deadline := time.Now().Add(2 * time.Second)
	for client.Status().State == remote.StateConnecting && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	start := time.Now()
	if _, err := client.Def(ctx, wire.SymbolRequest{Name: "X"}); !errors.Is(err, remote.ErrDisconnected) {
		t.Fatalf("Def err = %v, want ErrDisconnected", err)
	}
	if _, err := client.Refs(ctx, wire.SymbolRequest{Name: "X"}); !errors.Is(err, remote.ErrDisconnected) {
		t.Fatalf("Refs err = %v, want ErrDisconnected", err)
	}
	if _, err := client.At(ctx, remote.LookupKindDef, "a.go", 1, 1, "X"); !errors.Is(err, remote.ErrDisconnected) {
		t.Fatalf("At err = %v, want ErrDisconnected", err)
	}
	if err := client.SetLookupMode(ctx, remote.LookupModeOff); !errors.Is(err, remote.ErrDisconnected) {
		t.Fatalf("SetLookupMode err = %v, want ErrDisconnected", err)
	}
	if err := client.StopLookups(ctx); !errors.Is(err, remote.ErrDisconnected) {
		t.Fatalf("StopLookups err = %v, want ErrDisconnected", err)
	}
	if elapsed := time.Since(start); elapsed > loadbudget.Budget(500*time.Millisecond) {
		t.Fatalf("disconnected lookup RPCs took %v, expected fail-fast", elapsed)
	}
}

func TestRemoteLookupModeStatusStopAndReconnect(t *testing.T) {
	repo := makeGoGitRepo(t)
	srv, err := server.New(server.Options{
		Root:         repo,
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeGopls,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var connMu sync.Mutex
	var activeSrvConn net.Conn
	var dials atomic.Int32

	statuses := make(chan string, 16)
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/reconn",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			dials.Add(1)
			c1, c2 := net.Pipe()
			connMu.Lock()
			activeSrvConn = c2
			connMu.Unlock()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		BackoffMin:   20 * time.Millisecond,
		BackoffMax:   50 * time.Millisecond,
		PingInterval: -1,
		OnLookupStatus: func(st string) {
			statuses <- st
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	// Switch to index mode -> status becomes "off".
	if err := client.SetLookupMode(ctx, remote.LookupModeIndex); err != nil {
		t.Fatalf("SetLookupMode(index): %v", err)
	}
	if got := client.LookupStatus(); got != string(front.StatusOff) {
		t.Fatalf("LookupStatus = %q, want %q", got, front.StatusOff)
	}
	select {
	case st := <-statuses:
		if st != string(front.StatusOff) {
			t.Fatalf("OnLookupStatus = %q, want %q", st, front.StatusOff)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnLookupStatus(off)")
	}

	// Switch back to gopls -> status becomes "stopped" (lazy: gopls still not started).
	if err := client.SetLookupMode(ctx, remote.LookupModeGopls); err != nil {
		t.Fatalf("SetLookupMode(gopls): %v", err)
	}
	if got := client.LookupStatus(); got != string(front.StatusStopped) {
		t.Fatalf("LookupStatus = %q, want %q", got, front.StatusStopped)
	}

	// StopLookups succeeds cleanly.
	if err := client.StopLookups(ctx); err != nil {
		t.Fatalf("StopLookups: %v", err)
	}

	// Set desired mode to "off", then kill the pipe and let Client reconnect.
	if err := client.SetLookupMode(ctx, remote.LookupModeOff); err != nil {
		t.Fatalf("SetLookupMode(off): %v", err)
	}
	connMu.Lock()
	_ = activeSrvConn.Close()
	connMu.Unlock()

	// Wait for reconnect (dials >= 2 and StateConnected).
	deadline := time.Now().Add(5 * time.Second)
	for (dials.Load() < 2 || client.Status().State != remote.StateConnected) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if dials.Load() < 2 || client.Status().State != remote.StateConnected {
		t.Fatalf("expected reconnect, dials=%d state=%v", dials.Load(), client.Status().State)
	}

	// After reconnect, desired mode ("off") is still enforced on the server.
	res, err := client.Def(ctx, wire.SymbolRequest{Name: "ComputeAnswer"})
	if err != nil {
		t.Fatalf("Def after reconnect: %v", err)
	}
	if res.Fallback != lookup.NoteLookupsOff {
		t.Fatalf("expected ModeOff after reconnect, got fallback=%q layer=%q", res.Fallback, res.Layer)
	}
}
