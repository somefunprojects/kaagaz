package remote_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

const huntA3FakeGoplsDirEnv = "HUNT_A3_FAKE_GOPLS_RACE_DIR"
const huntA3FakeGoplsModeEnv = "HUNT_A3_FAKE_GOPLS_RACE_MODE"

func init() {
	if dir := os.Getenv(huntA3FakeGoplsDirEnv); dir != "" {
		runHuntA3RaceFakeGopls(dir, os.Getenv(huntA3FakeGoplsModeEnv))
		os.Exit(0)
	}
}

func runHuntA3RaceFakeGopls(stateDir, mode string) {
	in := bufio.NewReader(os.Stdin)
	reply := func(id json.RawMessage, result any) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
		fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(b), b)
	}

	var (
		latestURI       string
		sawV2           bool
		pendingDefID    json.RawMessage
		pendingRenameID json.RawMessage
	)

	defResultV2 := func(uri string) any {
		// In V2, "func Foo() {}" is on 0-based line 4, cols 5..8.
		return []map[string]any{{
			"uri": uri,
			"range": map[string]any{
				"start": map[string]any{"line": 4, "character": 5},
				"end":   map[string]any{"line": 4, "character": 8},
			},
		}}
	}
	renameResultV2 := func(uri string) any {
		return map[string]any{
			"changes": map[string]any{
				uri: []map[string]any{{
					"range": map[string]any{
						"start": map[string]any{"line": 4, "character": 5},
						"end":   map[string]any{"line": 4, "character": 8},
					},
					"newText": "Bar",
				}},
			},
		}
	}

	noteText := func(uri, text string) {
		if uri != "" {
			latestURI = uri
		}
		if strings.Contains(text, "MARKER_V2") {
			sawV2 = true
			if pendingDefID != nil {
				reply(pendingDefID, defResultV2(latestURI))
				pendingDefID = nil
			}
			if pendingRenameID != nil {
				reply(pendingRenameID, renameResultV2(latestURI))
				pendingRenameID = nil
			}
		}
	}

	for {
		n := -1
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSpace(line)
			if line == "" {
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
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(body, &msg) != nil || msg.Method == "" {
			continue
		}
		switch msg.Method {
		case "initialize":
			reply(msg.ID, map[string]any{
				"capabilities": map[string]any{
					"definitionProvider": true,
					"renameProvider":     true,
				},
			})
		case "textDocument/didOpen":
			var p struct {
				TextDocument struct {
					URI  string `json:"uri"`
					Text string `json:"text"`
				} `json:"textDocument"`
			}
			if json.Unmarshal(msg.Params, &p) == nil {
				noteText(p.TextDocument.URI, p.TextDocument.Text)
			}
		case "textDocument/didChange":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
				ContentChanges []struct {
					Text string `json:"text"`
				} `json:"contentChanges"`
			}
			if json.Unmarshal(msg.Params, &p) == nil && len(p.ContentChanges) > 0 {
				noteText(p.TextDocument.URI, p.ContentChanges[len(p.ContentChanges)-1].Text)
			}
		case "textDocument/definition":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if p.TextDocument.URI != "" {
				latestURI = p.TextDocument.URI
			}
			if mode == "rename-under-def" && !sawV2 {
				pendingDefID = append(json.RawMessage(nil), msg.ID...)
				_ = os.WriteFile(filepath.Join(stateDir, "def_paused"), []byte("1"), 0o644)
				continue
			}
			reply(msg.ID, defResultV2(latestURI))
		case "textDocument/rename":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if p.TextDocument.URI != "" {
				latestURI = p.TextDocument.URI
			}
			if mode == "def-under-rename" && !sawV2 {
				pendingRenameID = append(json.RawMessage(nil), msg.ID...)
				_ = os.WriteFile(filepath.Join(stateDir, "rename_paused"), []byte("1"), 0o644)
				continue
			}
			reply(msg.ID, renameResultV2(latestURI))
		case "shutdown":
			reply(msg.ID, nil)
		case "exit":
			return
		}
	}
}

func installHuntA3RaceGopls(t *testing.T, mode string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(binDir, "gopls")
	script := fmt.Sprintf("#!/bin/sh\nexport %s=%q\nexport %s=%q\nexec %q \"$@\"\n",
		huntA3FakeGoplsDirEnv, stateDir,
		huntA3FakeGoplsModeEnv, mode,
		exe,
	)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return stateDir
}

func waitMarkerFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for marker file %s", path)
}

func setupRaceRemoteRepo(t *testing.T, wsID string) (*server.Server, *remote.Client) {
	t.Helper()
	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(realTmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/race\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package race\nfunc Foo() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  wsID,
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeGopls,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/repo",
		Workspace: wire.Workspace{ID: wsID},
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
	t.Cleanup(func() { _ = rc.Close() })
	if err := rc.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
	return srv, rc
}

// BIG: remote/server/lookup.go handleLookupRename calls rf.update() directly
// without coordinating with lookupwire's fedText generation counter and
// discards rf.update()'s returned gen without checking whether overlays moved
// while h.Rename ran.
//   - Subtest rename_corrupts_inflight_lookup (R75b): an OpLookupRename arriving
//     during an in-flight OpLookupAt mutates gopls's overlay to rev 2 without
//     updating lookupwire's fedText.gen, so OpLookupAt returns Changed:false
//     with rev-2 line numbers stamped AskedFed:1.
//   - Subtest lookup_corrupts_inflight_rename: an OpLookupAt arriving during an
//     in-flight OpLookupRename mutates gopls's overlay to rev 2; handleLookupRename
//     never checks whether rf.gen moved and returns rev-2 byte offsets tagged
//     with FedRev:1 (which point past or into the wrong text of rev 1).
func TestZZHuntA3RemoteRenameConcurrentOverlayRace(t *testing.T) {
	const (
		textV1 = "package race\n// v1\nfunc Foo() {}\n// line4\n// line5 comment padding here\n"
		textV2 = "package race\n// MARKER_V2\n// shifted\n// shifted\nfunc Foo() {}\n"
	)

	t.Run("rename_corrupts_inflight_lookup", func(t *testing.T) {
		stateDir := installHuntA3RaceGopls(t, "rename-under-def")
		_, rc := setupRaceRemoteRepo(t, "ws-race-def")

		var ovMu sync.Mutex
		curOv := remote.DirtyOverlay{Path: "a.go", Rev: 1, Text: textV1}
		rc.SetUnsaved(func() []remote.DirtyOverlay {
			ovMu.Lock()
			defer ovMu.Unlock()
			return []remote.DirtyOverlay{curOv}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		type atRes struct {
			res wire.LookupResult
			err error
		}
		atCh := make(chan atRes, 1)
		go func() {
			res, err := rc.At(ctx, remote.LookupKindDef, "a.go", 3, 6, "Foo")
			atCh <- atRes{res: res, err: err}
		}()

		waitMarkerFile(t, filepath.Join(stateDir, "def_paused"), 5*time.Second)

		ovMu.Lock()
		curOv = remote.DirtyOverlay{Path: "a.go", Rev: 2, Text: textV2}
		ovMu.Unlock()

		if _, err := rc.Rename(ctx, "a.go", 5, 6, "Bar"); err != nil {
			t.Fatalf("concurrent Rename: %v", err)
		}

		got := <-atCh
		if got.err != nil {
			t.Fatalf("At: %v", got.err)
		}
		if !got.res.Changed {
			t.Fatalf("R75b violation: overlay changed from rev 1 to rev 2 via concurrent Rename while At was in flight, yet At returned Changed=false (Layer=%q, AskedFed=%d, Groups=%+v)",
				got.res.Layer, got.res.AskedFed, got.res.Groups)
		}
	})

	t.Run("lookup_corrupts_inflight_rename", func(t *testing.T) {
		stateDir := installHuntA3RaceGopls(t, "def-under-rename")
		_, rc := setupRaceRemoteRepo(t, "ws-race-rename")

		var ovMu sync.Mutex
		curOv := remote.DirtyOverlay{Path: "a.go", Rev: 1, Text: textV1}
		rc.SetUnsaved(func() []remote.DirtyOverlay {
			ovMu.Lock()
			defer ovMu.Unlock()
			return []remote.DirtyOverlay{curOv}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		type renRes struct {
			resp remote.LookupRenameResp
			err  error
		}
		renCh := make(chan renRes, 1)
		go func() {
			resp, err := rc.Rename(ctx, "a.go", 3, 6, "Bar")
			renCh <- renRes{resp: resp, err: err}
		}()

		waitMarkerFile(t, filepath.Join(stateDir, "rename_paused"), 5*time.Second)

		ovMu.Lock()
		curOv = remote.DirtyOverlay{Path: "a.go", Rev: 2, Text: textV2}
		ovMu.Unlock()

		if _, err := rc.At(ctx, remote.LookupKindDef, "a.go", 5, 6, "Foo"); err != nil {
			t.Fatalf("concurrent At: %v", err)
		}

		got := <-renCh
		if got.err != nil {
			// Refusing the stale rename because overlays moved mid-flight is the right behavior.
			return
		}
		for _, f := range got.resp.Files {
			if f.Path != "a.go" || !f.FromOpen {
				continue
			}
			for _, e := range f.Edits {
				if f.FedRev == 1 {
					if e.Start < 0 || e.End > len(textV1) || textV1[e.Start:e.End] != "Foo" {
						t.Fatalf("stale Rename corrupted offsets: returned FedRev=1 with edit [%d:%d] (len(textV1)=%d), computed against rev-2 overlay instead of refusing",
							e.Start, e.End, len(textV1))
					}
				}
			}
		}
	})
}
