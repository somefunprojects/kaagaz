package remote_test

// The lookup server exists twice: lookup/serve (in process) and
// remote/server. Each test here pins what local already does, so a remote
// host gets the same answer.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/lookup/serve"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

const driftWS = "ws-drift"

// driftRepo is a committed git worktree holding files (slash names).
func driftRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runGitLookup(t, dir, "init", "-b", "main")
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGitLookup(t, dir, "add", ".")
	runGitLookup(t, dir, "commit", "-m", "initial")
	return dir
}

// driftRemote is a server on root and a connected client.
func driftRemote(t *testing.T, root string, mode front.Mode) (context.Context, *server.Server, *remote.Client) {
	t.Helper()
	srv, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  driftWS,
		LockDir:      t.TempDir(),
		LookupMode:   mode,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	dial, stop := startPipeServer(t, srv)
	t.Cleanup(stop)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:         root,
		Workspace:    wire.Workspace{ID: driftWS},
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
	return ctx, srv, client
}

// driftLocal is what the in-process editor on root answers for pattern.
func driftLocal(t *testing.T, ctx context.Context, root, pattern string, bufs func() []ui.Unsaved) wire.LookupResult {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir()) // its gopls lock directory
	l, stop, err := serve.Lookups(root, "drift", bufs)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	res, err := l.Search(ctx, wire.SearchRequest{Pattern: pattern})
	if err != nil {
		t.Fatalf("local search: %v", err)
	}
	return res
}

func driftHits(r wire.LookupResult) []wire.LookupHit {
	var out []wire.LookupHit
	for _, g := range r.Groups {
		out = append(out, g.Hits...)
	}
	return out
}

func driftHit(r wire.LookupResult, path string) (wire.LookupHit, bool) {
	for _, h := range driftHits(r) {
		if h.Path == path {
			return h, true
		}
	}
	return wire.LookupHit{}, false
}

func driftCounts(r wire.LookupResult) []int {
	var out []int
	for _, g := range r.Groups {
		out = append(out, g.Count)
	}
	return out
}

// Local: offGate gates search too (lookup/serve/serve.go, pinned by
// TestH9ModeOffNothingAnswers).
func TestRemoteSearchModeOffNothingAnswers(t *testing.T) {
	root := driftRepo(t, map[string]string{"a.go": "package a\n\nfunc DriftNeedle() {}\n"})
	ctx, srv, client := driftRemote(t, root, front.ModeIndex)
	q := wire.SearchRequest{Pattern: "DriftNeedle"}

	before, err := client.Search(ctx, q)
	if err != nil || len(driftHits(before)) != 1 {
		t.Fatalf("search before off must match: %+v %v", before, err)
	}
	if err := client.SetLookupMode(ctx, remote.LookupModeOff); err != nil {
		t.Fatal(err)
	}
	off := func(t *testing.T, res wire.LookupResult, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if n := len(driftHits(res)); n != 0 || res.Fallback != lookup.NoteLookupsOff {
			t.Errorf("mode off: %d hits, layer %q, fallback %q; want 0 hits, fallback %q",
				n, res.Layer, res.Fallback, lookup.NoteLookupsOff)
		}
	}
	t.Run("client", func(t *testing.T) {
		res, err := client.Search(ctx, q)
		off(t, res, err)
	})
	t.Run("dt", func(t *testing.T) {
		dtA, dtB := inproc.Pipe()
		go func() { _ = srv.ServeDTConn(ctx, dtB) }()
		dt, err := wire.NewClient(ctx, dtA, wire.Options{Peer: "dt-drift", Workspace: wire.Workspace{ID: driftWS}})
		if err != nil {
			t.Fatal(err)
		}
		defer dt.Close()
		res, err := dt.Search(ctx, q)
		off(t, res, err)
	})
}

// Local: the buffers are Dirty for a search too, so index/lookup's
// dirtyIndex marks the hits, the result, and says so.
func TestRemoteSearchMarksUnsavedStale(t *testing.T) {
	root := driftRepo(t, map[string]string{
		"a.go": "package a\n\nfunc DriftNeedle() {}\n",
		"b.go": "package a\n\nfunc DriftNeedleToo() {}\n",
	})
	const unsaved = "package a\n\n// edited, not saved\nfunc DriftNeedle() {}\n"
	const note = "1 unsaved files not searched (the index reads disk)"

	ctx, _, client := driftRemote(t, root, front.ModeIndex)
	snap := buffer.New(rope.FromString(unsaved), buffer.Options{}).Snapshot()
	local := driftLocal(t, ctx, root, "DriftNeedle", func() []ui.Unsaved {
		return []ui.Unsaved{{Path: "a.go", Text: snap}}
	})
	if h, ok := driftHit(local, "a.go"); !ok || !h.Stale || !local.Stale || !slices.Contains(local.Notes, note) {
		t.Fatalf("the local reference does not hold: %+v", local)
	}

	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{Path: "a.go", Rev: 1, Text: unsaved}}
	})
	defer clear()
	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "DriftNeedle"})
	if err != nil {
		t.Fatal(err)
	}
	a, ok := driftHit(res, "a.go")
	if !ok {
		t.Fatalf("no hit in a.go: %+v", res)
	}
	if !a.Stale || !res.Stale || !slices.Contains(res.Notes, note) {
		t.Errorf("a.go unsaved: hit stale %v, result stale %v, notes %q; want true, true, %q",
			a.Stale, res.Stale, res.Notes, note)
	}
	if b, ok := driftHit(res, "b.go"); !ok || b.Stale {
		t.Errorf("saved b.go: present %v, stale %v; want present and not stale", ok, b.Stale)
	}
}

// Local: rooted.fix keeps a hit outside the editor's root, External under
// its absolute path, and says how many.
func TestRemoteSearchSubdirOutsideHitsExternal(t *testing.T) {
	top := driftRepo(t, map[string]string{
		"top/x.go":  "package top\n\nfunc DriftNeedle() {}\n",
		"sub/in.go": "package sub\n\nfunc DriftNeedle() {}\n",
	})
	root := filepath.Join(top, "sub")
	outside := filepath.Join(top, "top", "x.go")
	const note = "1 hits outside the editor's root sub/ (full paths)"

	ctx, _, client := driftRemote(t, root, front.ModeIndex)
	local := driftLocal(t, ctx, root, "DriftNeedle", nil)
	if h, ok := driftHit(local, outside); !ok || !h.External || !slices.Contains(local.Notes, note) {
		t.Fatalf("the local reference does not hold: %+v", local)
	}

	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "DriftNeedle"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := driftHit(res, "in.go"); !ok {
		t.Errorf("no root-relative hit in in.go: %+v", driftHits(res))
	}
	if h, ok := driftHit(res, outside); !ok || !h.External {
		t.Errorf("outside hit %s: present %v, external %v; hits %+v", outside, ok, h.External, driftHits(res))
	}
	if !slices.Contains(res.Notes, note) {
		t.Errorf("notes %q, want %q", res.Notes, note)
	}
	if got, want := driftCounts(res), driftCounts(local); !slices.Equal(got, want) {
		t.Errorf("group counts %v, local %v", got, want)
	}
}

const driftNoIdentEnv = "DRIFT_REMOTE_FAKE_GOPLS_NOIDENT"

// With driftNoIdentEnv set, this test binary is a gopls that refuses every
// rename as gopls does on whitespace.
func init() {
	if os.Getenv(driftNoIdentEnv) == "" {
		return
	}
	in := bufio.NewReader(os.Stdin)
	send := func(msg map[string]any) {
		msg["jsonrpc"] = "2.0"
		b, _ := json.Marshal(msg)
		fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(b), b)
	}
	for {
		n := -1
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				os.Exit(0)
			}
			if line = strings.TrimSpace(line); line == "" {
				break
			}
			if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
				n, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		if n < 0 {
			continue
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(in, body); err != nil {
			os.Exit(0)
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(body, &msg) != nil || msg.Method == "" {
			continue
		}
		switch msg.Method {
		case "initialize":
			send(map[string]any{"id": msg.ID, "result": map[string]any{"capabilities": map[string]any{}}})
		case "textDocument/rename":
			send(map[string]any{"id": msg.ID, "error": map[string]any{"code": 0, "message": "no identifier found"}})
		case "shutdown":
			send(map[string]any{"id": msg.ID, "result": nil})
		case "exit":
			os.Exit(0)
		}
	}
}

// Local: lookup/serve's makeRenameFunc says "at the caret".
func TestRemoteRenameNoIdentWording(t *testing.T) {
	const want = "no Go identifier at the caret to rename"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nexport %s=1\nexec %q \"$@\"\n", driftNoIdentEnv, exe)
	if err := os.WriteFile(filepath.Join(bin, "gopls"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := driftRepo(t, map[string]string{
		"go.mod": "module example.com/drift\n\ngo 1.21\n",
		"a.go":   "package drift\n\nfunc Foo() {}\n",
	})
	ctx, _, client := driftRemote(t, root, front.ModeGopls)
	_, err = client.Rename(ctx, "a.go", 2, 1, "Bar") // the blank line
	var we *wire.Error
	if !errors.As(err, &we) {
		t.Fatalf("Rename err = %v, want a wire error", err)
	}
	if we.Msg != want {
		t.Errorf("Rename message %q, want %q", we.Msg, want)
	}
}
