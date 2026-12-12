package serve

// Review findings (P1 & P2 through lookupwire.HoverAt + feed + offGate):
//  1. While gopls is loading a worktree (StatusLoading), lookupwire.HoverAt
//     runs l.fed BEFORE offGate/front checks readiness. Because f.live() is
//     non-nil during StatusLoading, feed.update calls h.Open and SENDS
//     textDocument/didOpen to gopls (breaking P1: "loading this worktree ...
//     nothing is sent to gopls"), bumps FedTracker (causing the in-flight
//     DefAt to drop its answer as noteFedMoved), AND offGate checks only
//     h.Gopls() == nil so service.LookupHover still walks the whole tree!
//  2. When an unsaved Go buffer is larger than workspace.MaxFile (not fed to
//     gopls, dirty[path] == -1), HoverAt discards feed notes and LookupHover
//     ignores r.Dirty, returning gopls's disk hover text as current (breaking P2).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
)

func readLogMethods(t *testing.T, logPath string) []string {
	t.Helper()
	b, err := os.ReadFile(logPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func countMethod(methods []string, want string) int {
	n := 0
	for _, m := range methods {
		if m == want {
			n++
		}
	}
	return n
}

func TestZZHoverSendsOverlayWhileLoading(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "lsp.log")
	holdPath := filepath.Join(dir, "hold")
	if err := os.WriteFile(holdPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	root, ws, fr, h := startFakeHandle(t, logPath, holdPath)
	var mu sync.Mutex
	var bufs []ui.Unsaved
	f := &feed{
		bufs: func() []ui.Unsaved { mu.Lock(); defer mu.Unlock(); return bufs },
		ov:   h,
		mode: h.ModeNow,
		root: root,
	}
	l := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, f.update)
	hover := hoverFunc(l)

	// Start a definition that adds the folder and blocks in gopls (StatusLoading).
	defDone := make(chan struct{})
	go func() {
		defer close(defDone)
		_, _ = l.DefAt(context.Background(), "a.go", 6, 9, "Hello")
	}()
	deadline := time.Now().Add(10 * time.Second)
	for h.Status() != front.StatusLoading {
		if time.Now().After(deadline) {
			_ = os.Remove(holdPath)
			<-defDone
			t.Fatalf("setup: status=%q, want StatusLoading", h.Status())
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Now user has an unsaved edit and rests pointer (hover) while worktree is loading.
	mu.Lock()
	bufs = []ui.Unsaved{{Path: "a.go", Text: snap(strings.Replace(hoverSrc, "hi.", "unsaved during load.", 1))}}
	mu.Unlock()

	refreshesBefore := ws.Stats().Refreshes

	text, why, err := hover(context.Background(), ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello"})

	_ = os.Remove(holdPath)
	<-defDone
	refreshesAfter := ws.Stats().Refreshes

	// Shutdown flushes the fake's stdin reader so every sent LSP message is logged.
	sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer scancel()
	_ = fr.Shutdown(sctx)

	didOpenAfter := countMethod(readLogMethods(t, logPath), "textDocument/didOpen")

	if didOpenAfter != 0 {
		t.Fatalf("BIG (P1): hover while StatusLoading sent %d textDocument/didOpen to gopls (refreshes +%d, got %q %q %v); want 0 sent and 0 refreshes",
			didOpenAfter, refreshesAfter-refreshesBefore, text, why, err)
	}
	if refreshesAfter != refreshesBefore {
		t.Fatalf("BIG (P1/cost): hover while StatusLoading walked the worktree (+%d refreshes); want 0", refreshesAfter-refreshesBefore)
	}
}

func TestZZHoverUnfedLargeBufferShowsDiskText(t *testing.T) {
	root, ws, _, h := startFakeHandle(t, "", "")
	// Warm gopls so it is ready and holds the worktree.
	snap0, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Definition(context.Background(), lookup.Loc{Path: filepath.Join(root, "a.go"), Line: 6, Col: 9}, snap0); err != nil {
		t.Fatal(err)
	}

	// Unsaved buffer larger than workspace.MaxFile (16 MiB): feed marks dirty["a.go"] = -1
	// and does NOT send it to gopls, so gopls still holds the disk text.
	huge := hoverSrc + "// " + strings.Repeat("x", workspace.MaxFile+1) + "\n"
	bufs := []ui.Unsaved{{Path: "a.go", Text: snap(huge)}}
	f := &feed{
		bufs: func() []ui.Unsaved { return bufs },
		ov:   h,
		mode: h.ModeNow,
		root: root,
	}
	l := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, f.update)
	hover := hoverFunc(l)

	text, why, err := hover(context.Background(), ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello"})
	if text != "" {
		t.Fatalf("BIG (P2): hover on unfed (>MaxFile) unsaved buffer returned disk hover text %q (why=%q, err=%v); want \"\" (dropped)", text, why, err)
	}
}
