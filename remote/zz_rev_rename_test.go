package remote_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
)

const revFakeGoplsEnv = "REV_REMOTE_FAKE_GOPLS_EDIT"

func init() {
	if editFile := os.Getenv(revFakeGoplsEnv); editFile != "" {
		runRevFakeGopls(editFile)
		os.Exit(0)
	}
}

func runRevFakeGopls(editFile string) {
	in := bufio.NewReader(os.Stdin)
	reply := func(id json.RawMessage, result any) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
		fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(b), b)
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
		}
		if json.Unmarshal(body, &msg) != nil || msg.Method == "" {
			continue
		}
		switch msg.Method {
		case "initialize":
			reply(msg.ID, map[string]any{"capabilities": map[string]any{}})
		case "textDocument/rename":
			b, err := os.ReadFile(editFile)
			if err != nil {
				reply(msg.ID, nil)
				continue
			}
			reply(msg.ID, json.RawMessage(b))
		case "shutdown":
			reply(msg.ID, nil)
		case "exit":
			return
		}
	}
}

func installFakeGopls(t *testing.T, workspaceEdit any) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	editPath := filepath.Join(dir, "rename.json")
	b, err := json.Marshal(workspaceEdit)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(editPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(binDir, "gopls")
	script := fmt.Sprintf("#!/bin/sh\nexport %s=%q\nexec %q \"$@\"\n", revFakeGoplsEnv, editPath, exe)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func fileURI(p string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(p)}).String()
}

// BIG: remote/server/lookup.go handleLookupRename only checks lexical
// filepath.Rel(ws.ID().Root, fe.Path) and strings.CutPrefix(slashTop, sub)
// without resolving symlinks via s.confine. When gopls returns edits through
// a symlink pointing outside the workspace (or outside sub), handleLookupRename
// returns the escaping path to the remote client instead of refusing with
// wire.CodeOutside. Because the remote client has w.ids == nil, ui/rename.go's
// validateRenameResult also only checks lexically and applies open-file edits
// before Store.Read rejects the symlink during disk apply.
func TestZZRevRemoteRenameRefusesSymlinkEscapeFromWorkspace(t *testing.T) {
	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(realTmp, "repo")
	outside := filepath.Join(realTmp, "outside")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/rem\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(repo, "a.go")
	if err := os.WriteFile(fileA, []byte("package rem\nfunc Foo() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "ext.go")
	if err := os.WriteFile(outsideFile, []byte("package ext\nfunc Foo() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(repo, "escape.go")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Fatal(err)
	}

	installFakeGopls(t, map[string]any{
		"changes": map[string]any{
			fileURI(fileA): []map[string]any{{
				"range":   map[string]any{"start": map[string]any{"line": 1, "character": 5}, "end": map[string]any{"line": 1, "character": 8}},
				"newText": "Bar",
			}},
			fileURI(escapeLink): []map[string]any{{
				"range":   map[string]any{"start": map[string]any{"line": 1, "character": 5}, "end": map[string]any{"line": 1, "character": 8}},
				"newText": "Bar",
			}},
		},
	})

	srv, err := server.New(server.Options{
		Root:         repo,
		WorkspaceID:  "ws-rev-escape",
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

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/repo",
		Workspace: wire.Workspace{ID: "ws-rev-escape"},
		Dial: func(ctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	resp, err := rc.Rename(ctx, "a.go", 2, 6, "Bar")
	if err == nil {
		t.Fatalf("expected symlink escape rename to be refused with wire.ErrOutside, got %+v", resp)
	}
	if !errors.Is(err, wire.ErrOutside) && !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err = %v, want wire.ErrOutside / outside workspace refusal", err)
	}
}
