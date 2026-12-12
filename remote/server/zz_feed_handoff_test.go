package server

// Reviewer tests (host stream, feed handoff). remote/server/lookup.go's
// remoteFeed parks one request's client overlays (unsaved buffers) in a slot
// shared by every request. A request that gives up (its budget runs out, or
// its caller cancels) while its lookup goroutine still waits behind a slow
// feed leaves that goroutine to run the feed later: it then takes the NEXT
// request's overlays, and that request's own feed finds none. These tests
// drive the server's registered request handlers only; the gopls opener is a
// fake that can block and that records what it was fed. What each request's
// lookup saw as unsaved (lookup.Request.Dirty) is read from its answer: a
// by-name lookup whose one definition lies in an unsaved file answers with
// "<file>" + lookup.NoteUnsavedDef and "1 unsaved files not searched", and
// asks gopls (here: none on PATH) otherwise.

import (
	"context"
	"encoding/json"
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
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// zzFeedOpener stands in for gopls's overlay store (remoteFeed's opener).
type zzFeedOpener struct {
	mu     sync.Mutex
	opened []string // base name + "\x00" + text, in call order
	closed []string // base names, in call order

	// open, if set, runs on every Open after it is recorded; its error is Open's.
	open func(base, text string) error
}

func (o *zzFeedOpener) Open(path string, _ int64, text string) error {
	base := filepath.Base(path)
	o.mu.Lock()
	o.opened = append(o.opened, base+"\x00"+text)
	fn := o.open
	o.mu.Unlock()
	if fn != nil {
		return fn(base, text)
	}
	return nil
}

func (o *zzFeedOpener) Close(path string) error {
	o.mu.Lock()
	o.closed = append(o.closed, filepath.Base(path))
	o.mu.Unlock()
	return nil
}

// zzFeedRepo is a git worktree (a .git directory, no git needed) holding a
// Go module and one file per name: name.go declaring func Foo<Name>.
func zzFeedRepo(t *testing.T, names []string) string {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/zzfeed\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		body := fmt.Sprintf("package zzfeed\n\nfunc Foo%s() {}\n", n)
		if err := os.WriteFile(filepath.Join(repo, n+".go"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return repo
}

// zzNoGopls leaves no gopls (and no go to find one with) for this process,
// so nothing here starts a real gopls: a question gopls would answer is
// refused at once ("gopls is not available").
func zzNoGopls(t *testing.T) {
	t.Helper()
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	t.Setenv("GOPATH", t.TempDir())
}

// zzFeedServer is a Server over repo in gopls mode whose feed sends to o
// instead of gopls. The lookups are started through the registered
// set-mode handler; only the opener is replaced.
func zzFeedServer(t *testing.T, repo string, o *zzFeedOpener) *Server {
	t.Helper()
	s, err := New(Options{
		Root:         repo,
		WorkspaceID:  "ws-zz-feed",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeGopls,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := zzCall(ctx, s, remote.OpLookupSetMode, remote.LookupModeReq{Mode: remote.LookupModeGopls}); err != nil {
		t.Fatalf("set mode gopls: %v", err)
	}
	s.lkMu.Lock()
	rf := s.lkFeed
	s.lkMu.Unlock()
	if rf == nil {
		t.Fatal("set mode did not start the lookups (no feed)")
	}
	rf.ov = o
	return s
}

// zzCall runs the handler the server registered for op, as a request from
// the workspace stream would.
func zzCall(ctx context.Context, s *Server, op string, args any) (any, error) {
	b, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	h := s.handlers[op]
	s.mu.RUnlock()
	if h == nil {
		return nil, fmt.Errorf("no handler registered for %q", op)
	}
	return h(ctx, &wire.Request{Op: op, Args: b})
}

// zzLookup runs a by-name refs or def request and decodes its answer.
func zzLookup(ctx context.Context, s *Server, op string, r remote.LookupSymbolReq) (wire.LookupResult, error) {
	v, err := zzCall(ctx, s, op, r)
	if err != nil {
		return wire.LookupResult{}, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return wire.LookupResult{}, err
	}
	var w remote.LookupWireResult
	if err := json.Unmarshal(b, &w); err != nil {
		return wire.LookupResult{}, err
	}
	return w.ToLookupResult(), nil
}

func zzOverlay(name string, rev int64, text string) []remote.DirtyOverlay {
	return []remote.DirtyOverlay{{Path: name + ".go", Rev: rev, Text: text}}
}

// TestZZRenameFeedsOwnOverlaysAfterAbandonedDef: a def that gave up behind a
// slow feed must not take the overlays of the rename that comes after it.
//
// C's feed blocks in the opener (a slow gopls). A, a def with its own
// unsaved file, waits behind it and gives up at its budget. Then a rename
// with its own unsaved fr.go comes; the opener refuses fr.go's text
// (front.ErrNotFed), so a rename whose feed handled its own overlay must
// refuse ("could not send unsaved edits to gopls"). Today A's abandoned
// goroutine runs the feed first, takes the rename's overlay and spends it on
// its own dropped answer; the rename's feed finds no overlay, and the rename
// goes on to gopls over the text on disk (here it reaches "gopls is not
// available", which a person reads as "start gopls and try again").
func TestZZRenameFeedsOwnOverlaysAfterAbandonedDef(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"fc", "fa", "fr"})

	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	o := &zzFeedOpener{open: func(base, _ string) error {
		switch base {
		case "fc.go":
			enteredOnce.Do(func() { close(entered) })
			<-release
		case "fr.go":
			return front.ErrNotFed
		}
		return nil
	}}
	s := zzFeedServer(t, repo, o)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// C: its feed holds the feed lock, blocked in the opener.
	cDone := make(chan error, 1)
	go func() {
		_, err := zzLookup(ctx, s, remote.OpLookupDef, remote.LookupSymbolReq{
			Req:         wire.SymbolRequest{Name: "Foofc", BudgetMS: 100},
			Overlays:    zzOverlay("fc", 1, "package zzfeed\n\n// unsaved C\nfunc Foofc() {}\n"),
			HasOverlays: true,
		})
		cDone <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("C's feed never reached the opener")
	}

	// A: waits behind C's feed, and gives up at its budget.
	aRes, aErr := zzLookup(ctx, s, remote.OpLookupDef, remote.LookupSymbolReq{
		Req:         wire.SymbolRequest{Name: "Foofa", BudgetMS: 100},
		Overlays:    zzOverlay("fa", 2, "package zzfeed\n\n// unsaved A\nfunc Foofa() {}\n"),
		HasOverlays: true,
	})
	if aErr != nil || !aRes.TimedOut {
		t.Logf("A did not give up at its budget as set up (err=%v, TimedOut=%v): the scenario may not have formed", aErr, aRes.TimedOut)
	}

	// R: a rename with its own unsaved fr.go.
	type renOut struct {
		v   any
		err error
	}
	rDone := make(chan renOut, 1)
	go func() {
		v, err := zzCall(ctx, s, remote.OpLookupRename, remote.LookupRenameReq{
			Path:        "fr.go",
			Line:        3,
			Col:         6,
			NewName:     "Bar",
			Overlays:    zzOverlay("fr", 7, "package zzfeed\n\n// unsaved R\nfunc Foofr() {}\n"),
			HasOverlays: true,
		})
		rDone <- renOut{v, err}
	}()
	// Let R reach the feed and wait there behind C (and behind A's
	// abandoned goroutine, which waits there since before). Nothing R does
	// can be observed from outside while it waits, so this is a pause, not
	// a handshake.
	time.Sleep(300 * time.Millisecond)
	releaseOnce.Do(func() { close(release) })

	var got renOut
	select {
	case got = <-rDone:
	case <-ctx.Done():
		t.Fatal("the rename did not answer")
	}
	<-cDone

	o.mu.Lock()
	opened := append([]string(nil), o.opened...)
	o.mu.Unlock()
	if got.err == nil {
		t.Fatalf("rename answered %+v; want a refusal: the opener refused fr.go's unsaved text (ErrNotFed), so a rename fed its own overlay cannot rename over it (opener saw %q)", got.v, opened)
	}
	msg := got.err.Error()
	if !strings.Contains(msg, "rename refused") && !strings.Contains(msg, "rename aborted") {
		t.Fatalf("rename err = %q; want it refused for its unsaved fr.go (\"could not send unsaved edits to gopls\"): its own feed found no overlay, because the def that gave up before it took the overlay (opener saw %q)", msg, opened)
	}
}

// TestZZFeedConcurrentAbandonsOwnDirty: many concurrent refs and def
// requests, each with its own unsaved file, about half of them giving up
// at once (a 1 ms budget, or a caller who cancels): every request that
// answers must have looked up with its own unsaved file and no other one.
//
// Meant to run under -race as well: end() reads and writes the shared
// done/pending/onConsume without the feed's lock (the race detector
// catches that), and a request that gives up just as another goroutine's
// feed consumes its overlays unlocks the entry lock twice, which ends the
// process ("sync: unlock of unlocked mutex") and cannot be caught here.
func TestZZFeedConcurrentAbandonsOwnDirty(t *testing.T) {
	zzNoGopls(t)
	const n = 48
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("f%02d", i)
	}
	repo := zzFeedRepo(t, names)
	var opens atomic.Int64
	o := &zzFeedOpener{open: func(string, string) error {
		opens.Add(1)
		time.Sleep(3 * time.Millisecond) // a slow gopls: feeds queue up
		return nil
	}}
	s := zzFeedServer(t, repo, o)

	type answer struct {
		i   int
		res wire.LookupResult
		err error
	}
	for round := range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		start := make(chan struct{})
		out := make(chan answer, n)
		for i := range n {
			go func() {
				<-start
				op := remote.OpLookupDef
				if i%3 == 1 {
					op = remote.OpLookupRefs
				}
				budget := 20000 // answers: its Dirty is checked
				rctx, rcancel := context.WithCancel(ctx)
				defer rcancel()
				switch i % 4 {
				case 0:
					budget = 1 // gives up at once
				case 2:
					var c context.CancelFunc
					rctx, c = context.WithTimeout(ctx, time.Millisecond) // the caller cancels
					defer c()
				}
				res, err := zzLookup(rctx, s, op, remote.LookupSymbolReq{
					Req:         wire.SymbolRequest{Name: "Foo" + names[i], BudgetMS: budget},
					Overlays:    zzOverlay(names[i], int64(1000*round+i+1), fmt.Sprintf("package zzfeed\n\n// unsaved %s round %d\nfunc Foo%s() {}\n", names[i], round, names[i])),
					HasOverlays: true,
				})
				out <- answer{i, res, err}
			}()
		}
		close(start)
		answered := 0
		for range n {
			a := <-out
			if a.err != nil || a.res.TimedOut {
				continue
			}
			answered++
			own := names[a.i] + ".go"
			wantFallback := own + lookup.NoteUnsavedDef
			one := false
			for _, note := range a.res.Notes {
				if strings.Contains(note, "1 unsaved files not searched") {
					one = true
				}
			}
			if a.res.Fallback != wantFallback || !one {
				t.Errorf("round %d request %d (%s, unsaved %s): Fallback=%q Notes=%q; want Fallback %q and \"1 unsaved files not searched\": the lookup did not see exactly its own unsaved file (another request's feed took or replaced its overlays)",
					round, a.i, names[a.i], own, a.res.Fallback, a.res.Notes, wantFallback)
			}
		}
		cancel()
		if answered == 0 {
			t.Fatalf("round %d: no request answered within its budget; the test checked nothing", round)
		}
	}
	if opens.Load() == 0 {
		t.Fatal("the opener was never called: the feed did not send to the fake gopls")
	}
}

// TestZZDtRefsModeOffAsksClientNothing: with lookups off, refs, def and
// search asked by a stock dt (or kgz) over the server's control channel
// answer without asking the connected editor for its unsaved buffers
// (OpLookupUnsaved): nothing would use them, and each ask is a round trip
// to the editor (up to 2 s when it is slow). Today the dt bridge's Refs and
// Def ask first, whatever the mode.
func TestZZDtRefsModeOffAsksClientNothing(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"fa"})
	s, err := New(Options{
		Root:         repo,
		WorkspaceID:  "ws-zz-off",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeOff,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var asked atomic.Int64
	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/zzoff",
		Workspace: wire.Workspace{ID: "ws-zz-off"},
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = s.ServeStream(dctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rc.Close() })
	if err := rc.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
	// The client gathers its unsaved buffers only to answer OpLookupUnsaved
	// here: the test asks no lookup through the client itself.
	rc.SetUnsaved(func() []remote.DirtyOverlay {
		asked.Add(1)
		return zzOverlay("fa", 3, "package zzfeed\n\n// unsaved\nfunc Foofa() {}\n")
	})
	for s.getActivePeer() == nil { // ServeStream sets it before WaitConnected can return; guard anyway
		select {
		case <-ctx.Done():
			t.Fatal("the workspace stream never became the server's active peer")
		case <-time.After(5 * time.Millisecond):
		}
	}

	dtL := inproc.Listen("zz-dt-mode-off")
	t.Cleanup(func() { _ = dtL.Close() })
	go func() { _ = s.ServeDTListener(ctx, dtL) }()
	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dt, err := wire.NewClient(ctx, rw, wire.Options{Peer: "dt-zz", Workspace: wire.Workspace{ID: "ws-zz-off"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dt.Close() })

	if _, err := dt.Refs(ctx, wire.SymbolRequest{Name: "Foofa"}); err != nil {
		t.Logf("dt refs (mode off): %v", err)
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("dt refs with lookups off asked the editor for its unsaved buffers %d times; want none", n)
	}
	if _, err := dt.Def(ctx, wire.SymbolRequest{Name: "Foofa"}); err != nil {
		t.Logf("dt def (mode off): %v", err)
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("dt def with lookups off asked the editor for its unsaved buffers %d times; want none", n)
	}
	if _, err := dt.Search(ctx, wire.SearchRequest{Pattern: "Foofa"}); err != nil {
		t.Logf("dt search (mode off): %v", err)
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("dt search with lookups off asked the editor for its unsaved buffers %d times; want none", n)
	}
}
