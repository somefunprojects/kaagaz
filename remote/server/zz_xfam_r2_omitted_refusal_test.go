package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

const zzR2FakeGoplsErrEnv = "ZZ_XFAM_R2_FAKE_GOPLS_ERR"

func init() {
	if msg := os.Getenv(zzR2FakeGoplsErrEnv); msg != "" {
		runZZR2FakeGoplsErr(msg)
		os.Exit(0)
	}
}

func runZZR2FakeGoplsErr(errMsg string) {
	in := bufio.NewReader(os.Stdin)
	writeMsg := func(v any) {
		b, _ := json.Marshal(v)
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
			writeMsg(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"capabilities": map[string]any{}}})
		case "textDocument/definition", "textDocument/references", "textDocument/implementation":
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"error":   map[string]any{"code": -32603, "message": errMsg},
			})
		case "shutdown":
			writeMsg(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": nil})
		case "exit":
			return
		}
	}
}

func installZZR2FakeGoplsErr(t *testing.T, errMsg string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	wrapper := filepath.Join(binDir, "gopls")
	script := fmt.Sprintf("#!/bin/sh\nexport %s=%q\nexec %q \"$@\"\n", zzR2FakeGoplsErrEnv, errMsg, exe)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestZZXfamR2OmittedGoplsRefusalNotStale: index/lookup returns Layer="gopls"
// with Fallback set and Stale=false on gopls refusals (ErrNoIdent and gopls
// RPC errors). omittedStale only skips res.Layer == "", so with Omitted > 0
// it sets Stale=true on gopls refusals (promising Stale only when an answer
// was given, never on a refusal, and diverging from local where Stale=false).
func TestZZXfamR2OmittedGoplsRefusalNotStale(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	for _, tc := range []struct {
		name               string
		rpcErr             string
		wantFallbackSubstr string
	}{
		{"no_ident", "no identifier found", lookup.ErrNoIdent.Error()},
		{"gopls_error", "internal analysis failure", "gopls error:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installZZR2FakeGoplsErr(t, tc.rpcErr)
			repo := zzFeedRepo(t, []string{"fa"})
			s, err := New(Options{
				Root:         repo,
				WorkspaceID:  "ws-zz-r2-refusal-" + tc.name,
				LockDir:      t.TempDir(),
				LookupMode:   front.ModeGopls,
				PingInterval: -1,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })

			// Baseline (Omitted=0, even with an unfed Large Go overlay): Stale=false.
			base := zzAtRaw(t, ctx, s, remote.LookupAtReq{
				Kind:        remote.LookupKindDef,
				Path:        "fa.go",
				Line:        3,
				Col:         6,
				Name:        "Foofa",
				Overlays:    []remote.DirtyOverlay{{Path: "fa.go", Rev: 1, Large: true}},
				HasOverlays: true,
				Omitted:     0,
			})
			if base.Layer != wire.LayerGopls || !strings.Contains(base.Fallback, tc.wantFallbackSubstr) || base.Stale {
				t.Fatalf("baseline %s: layer=%q fallback=%q stale=%v; want layer=gopls fallback containing %q stale=false",
					tc.name, base.Layer, base.Fallback, base.Stale, tc.wantFallbackSubstr)
			}

			// With Omitted=2: same gopls refusal must remain Stale=false.
			got := zzAtRaw(t, ctx, s, remote.LookupAtReq{
				Kind:        remote.LookupKindDef,
				Path:        "fa.go",
				Line:        3,
				Col:         6,
				Name:        "Foofa",
				HasOverlays: true,
				Omitted:     2,
			})
			if got.Layer != wire.LayerGopls || !strings.Contains(got.Fallback, tc.wantFallbackSubstr) {
				t.Fatalf("omitted %s: unexpected layer=%q fallback=%q; want layer=gopls fallback containing %q",
					tc.name, got.Layer, got.Fallback, tc.wantFallbackSubstr)
			}
			if got.Stale {
				t.Errorf("omitted %s refusal marked Stale=true (Layer=%q Fallback=%q Notes=%q); want Stale=false on a refusal",
					tc.name, got.Layer, got.Fallback, got.Notes)
			}
		})
	}
}
