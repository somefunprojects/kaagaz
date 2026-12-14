package serve

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
)

func nometaServeFakeGopls(t *testing.T, errMsg string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "nometa-serve-fake.sh")
	body := `#!/bin/sh
exec python3 -c '
import sys, json
err_msg = sys.argv[1]
def read_msg():
    n = 0
    while True:
        line = sys.stdin.buffer.readline()
        if not line:
            return None
        s = line.strip()
        if not s:
            break
        if s.lower().startswith(b"content-length:"):
            n = int(s.split(b":", 1)[1].strip())
    return json.loads(sys.stdin.buffer.read(n))
def send_msg(obj):
    raw = json.dumps(obj).encode()
    sys.stdout.buffer.write(b"Content-Length: %d\r\n\r\n" % len(raw) + raw)
    sys.stdout.buffer.flush()
while True:
    msg = read_msg()
    if msg is None:
        break
    m, mid = msg.get("method", ""), msg.get("id")
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"capabilities": {}}})
    elif m in ("textDocument/definition", "textDocument/rename"):
        send_msg({"jsonrpc": "2.0", "id": mid, "error": {"code": 0, "message": err_msg}})
    elif m == "textDocument/hover":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"contents": {"kind": "plaintext", "value": "func Hello() int"}}})
    elif m == "exit":
        sys.exit(0)
    elif mid is not None:
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
' ` + "'" + errMsg + "'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

// Guard: through lookup/serve and index/lookup, a first Definition or Rename answered
// with "no package metadata for file" or "no identifier found" preserves the person's
// error words and unlocks hover on the worktree immediately (not stuck "gopls loading").
func TestZZRevNoMetaServeErrorWordsAndHoverUnlocked(t *testing.T) {
	for _, tc := range []struct {
		name        string
		rpcErr      string
		kind        string // def or rename
		wantContain string
	}{
		{"def_nometa", "no package metadata for file file:///x/a.go", "def", "no package metadata for file"},
		{"def_noident", "no identifier found", "def", lookup.ErrNoIdent.Error()},
		{"rename_nometa", "no package metadata for file file:///x/a.go", "rename", "rename refused by gopls: no package metadata for file"},
		{"rename_noident", "no identifier found", "rename", "no Go identifier at the caret to rename"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for name, text := range map[string]string{"go.mod": afMod, "a.go": hoverSrc} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
				t.Fatalf("git init: %s %v", out, err)
			}
			ws, err := workspace.Open(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			fr := front.New(front.Options{Binary: nometaServeFakeGopls(t, tc.rpcErr)})
			t.Cleanup(func() {
				c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = fr.Shutdown(c)
			})
			h := fr.Handle(root, front.ModeGopls, nil)
			t.Cleanup(h.Release)

			svc := lookup.New(ws, h)
			l := lookupwire.New(svc, nil)
			hv := hoverFunc(l, func() []ui.Unsaved { return nil })

			if tc.kind == "def" {
				res, err := l.At(context.Background(), lookup.KindDef, "a.go", 6, 9, "Hello")
				if err != nil {
					t.Fatalf("At err = %v", err)
				}
				if !strings.Contains(res.Fallback, tc.wantContain) {
					t.Fatalf("Fallback = %q, want substring %q", res.Fallback, tc.wantContain)
				}
			} else {
				ren := makeRenameFunc(ws, h, nil, nil, false, "")
				_, err := ren(context.Background(), ui.RenameRequest{Path: "a.go", Line: 6, Col: 9, NewName: "Hi"})
				if err == nil || !strings.Contains(err.Error(), tc.wantContain) {
					t.Fatalf("Rename err = %v, want substring %q", err, tc.wantContain)
				}
			}

			if st, hr := h.Status(), h.HoverReady(); st != front.StatusReady || hr != "" {
				t.Fatalf("after %s: status=%q HoverReady=%q; want ready, \"\"", tc.name, st, hr)
			}
			seen := workspace.Blob(sha256.Sum256([]byte(hoverSrc)))
			text, why, err := hv(context.Background(), ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Seen: seen})
			if err != nil || why != "" || text != "func Hello() int" {
				t.Fatalf("hover after %s: text=%q why=%q err=%v; want func Hello() int", tc.name, text, why, err)
			}
		})
	}
}
