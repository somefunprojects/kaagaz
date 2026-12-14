package lookup

// Review tests for hover send on a rest (cfc6703bd).
//
// Finding 1 (BIG, MADE): index/lookup/service.go:hover ignores r.Name after
// s.ws.Refresh(ctx). When a clean tab has not yet reloaded a file that changed
// on disk (the clean-tab hole: an agent, git checkout or gofmt replaced or
// shifted the symbol at r.Pos), leg 1 refuses "changed since walked", leg 2
// walks the new disk bytes, sends them to gopls, checks last.Unchanged against
// the NEW snapshot (which passes), and returns hover text for the NEW symbol
// at that line/col even though r.Name names the old symbol still in the buffer.

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

type snapHoverSender struct {
	errHoverer
	hover     func(ctx context.Context, at Loc, snap *workspace.Snapshot) (string, error)
	hoverSend func(ctx context.Context, at Loc, snap *workspace.Snapshot) (string, error)
}

func (h snapHoverSender) Hover(ctx context.Context, at Loc, snap *workspace.Snapshot) (string, error) {
	return h.hover(ctx, at, snap)
}

func (h snapHoverSender) HoverSend(ctx context.Context, at Loc, snap *workspace.Snapshot) (string, error) {
	return h.hoverSend(ctx, at, snap)
}

// TestZZRevHoverSendWrongSymbolOnCleanTabDiskChange proves that when a file
// changes on disk under an open clean tab so (Line, Col) now holds a different
// identifier (World instead of Hello), LookupHover carrying the clean tab's
// Seen hash for v1 refuses "not the text shown" with 0 walks and 0 sends; once
// the tab reloads (Seen = v2's hash) it walks once, sends once, and returns
// World's hover text.
func TestZZRevHoverSendWrongSymbolOnCleanTabDiskChange(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	aPath := filepath.Join(root, "a.go")
	v1 := "package p\n\nfunc Hello() int { return 1 }\nfunc World() string { return \"x\" }\n\nvar X = Hello()\n"
	v2 := "package p\n\nfunc Hello() int { return 1 }\nfunc World() string { return \"x\" }\n\nvar X = World()\n"
	if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h1 := snap.Files["a.go"]
	h2 := workspace.Blob(sha256.Sum256([]byte(v2)))
	// Simulate gopls answering hover for whatever identifier stands at at in snap.
	answerAt := func(_ context.Context, at Loc, snap *workspace.Snapshot) (string, error) {
		rel, err := filepath.Rel(root, at.Path)
		if err != nil {
			return "", err
		}
		switch ident := index.IdentAt(snap, filepath.ToSlash(rel), at.Line, at.Col); ident {
		case "Hello":
			return "func Hello() int", nil
		case "World":
			return "func World() string", nil
		default:
			return "", nil
		}
	}
	sends := 0
	svc := New(ws, snapHoverSender{
		hover: answerAt,
		hoverSend: func(ctx context.Context, at Loc, snap *workspace.Snapshot) (string, error) {
			sends++
			return answerAt(ctx, at, snap)
		},
	}).(Hovers)

	// Baseline: buffer and disk agree on Hello at 6:9.
	text, why, err := svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 6, Col: 9},
		Seen: h1,
	})
	if err != nil || text != "func Hello() int" || why != "" {
		t.Fatalf("baseline: got text=%q why=%q err=%v, want %q", text, why, err, "func Hello() int")
	}

	// Disk changes under the clean tab: line 6 col 9 is now World, while the
	// buffer still shows v1 (Seen: h1).
	if err := os.WriteFile(aPath, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	walks0 := ws.Stats().Refreshes
	text, why, err = svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 6, Col: 9},
		Seen: h1,
	})
	if err != nil || text != "" || why != "not the text shown" {
		t.Fatalf("stale clean-tab hover: got text=%q why=%q err=%v; want empty text, why=%q", text, why, err, "not the text shown")
	}
	if w := ws.Stats().Refreshes - walks0; w != 0 || sends != 0 {
		t.Fatalf("stale clean-tab hover did %d walks and %d sends; want 0, 0", w, sends)
	}

	// Once the tab reloads (Seen: h2), it walks once, sends once, and answers World.
	text, why, err = svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 6, Col: 9},
		Seen: h2,
	})
	if err != nil || text != "func World() string" || why != "" {
		t.Fatalf("reloaded tab hover: got text=%q why=%q err=%v; want %q", text, why, err, "func World() string")
	}
	if w := ws.Stats().Refreshes - walks0; w != 1 || sends != 1 {
		t.Fatalf("reloaded tab hover did %d walks and %d sends; want 1, 1", w, sends)
	}
}
