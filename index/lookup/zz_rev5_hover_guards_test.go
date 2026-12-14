package lookup

// Round-5 re-check passing guard tests for the round-1 fix pass (6edd95db5)
// in index/lookup:
//   - Question 3: leg 2 returning NotAsIs never recurses or runs twice; leg 1
//     returning non-empty text never triggers leg 2.
//   - Question 4: cmp.Or(err, ctx.Err()) after Refresh returns ctx.Err() with
//     0 sends when ctx cancels during HoverReady/Refresh.

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

type readyHoverSender struct {
	snapHoverSender
	ready func() string
}

func (r readyHoverSender) HoverReady() string {
	if r.ready != nil {
		return r.ready()
	}
	return ""
}

// TestZZRev5HoverAgainFlagNeverRecursesOrRunsOnText guards Question 3:
// leg 2 returning NotAsIs runs HoverSend at most once (no second leg 2),
// and leg 1 returning non-empty text never sets again or calls HoverSend.
func TestZZRev5HoverAgainFlagNeverRecursesOrRunsOnText(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	aPath := filepath.Join(root, "a.go")
	v1 := "package p\n\nfunc F() int { return 1 }\n"
	if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h1 := snap.Files["a.go"]

	t.Run("leg2_NotAsIs_runs_once", func(t *testing.T) {
		hovers, sends := 0, 0
		svc := New(ws, readyHoverSender{
			snapHoverSender: snapHoverSender{
				hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
					hovers++
					return "", &NotAsIs{Why: "other"}
				},
				hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
					sends++
					return "", &NotAsIs{Why: "unsaved buffer"}
				},
			},
		}).(Hovers)

		walks0 := ws.Stats().Refreshes
		text, why, err := svc.LookupHover(context.Background(), Request{
			Pos:  &Pos{Path: "a.go", Line: 3, Col: 6},
			Seen: h1,
		})
		if err != nil || text != "" || why != "unsaved buffer" {
			t.Fatalf("got text=%q why=%q err=%v, want silent %q", text, why, err, "unsaved buffer")
		}
		if hovers != 1 || sends != 1 || ws.Stats().Refreshes-walks0 != 1 {
			t.Fatalf("hovers=%d sends=%d walks=%d, want 1, 1, 1", hovers, sends, ws.Stats().Refreshes-walks0)
		}
	})

	t.Run("leg1_text_never_runs_leg2", func(t *testing.T) {
		sends := 0
		svc := New(ws, readyHoverSender{
			snapHoverSender: snapHoverSender{
				hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
					return "func F() int", nil
				},
				hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
					sends++
					return "should not run", nil
				},
			},
		}).(Hovers)

		walks0 := ws.Stats().Refreshes
		text, why, err := svc.LookupHover(context.Background(), Request{
			Pos:  &Pos{Path: "a.go", Line: 3, Col: 6},
			Seen: h1,
		})
		if err != nil || text != "func F() int" || why != "" {
			t.Fatalf("got text=%q why=%q err=%v", text, why, err)
		}
		if sends != 0 || ws.Stats().Refreshes-walks0 != 0 {
			t.Fatalf("sends=%d walks=%d, want 0, 0", sends, ws.Stats().Refreshes-walks0)
		}
	})
}

// TestZZRev5HoverCancelDuringReadyOrRefreshSendsNothing guards Question 4:
// when ctx cancels right before Refresh (during HoverReady), leg 2 returns
// ctx.Err() and sends nothing.
func TestZZRev5HoverCancelDuringReadyOrRefreshSendsNothing(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	aPath := filepath.Join(root, "a.go")
	v1 := "package p\n\nfunc F() int { return 1 }\n"
	v2 := "package p\n\nfunc F() string { return \"two\" }\n"
	if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aPath, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	h2 := workspace.Blob(sha256.Sum256([]byte(v2)))

	ctx, cancel := context.WithCancel(context.Background())
	sends := 0
	svc := New(ws, readyHoverSender{
		snapHoverSender: snapHoverSender{
			hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
				t.Fatal("leg 1 should not call Hover when tab is ahead of walk")
				return "", nil
			},
			hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
				sends++
				return "func F() string", nil
			},
		},
		ready: func() string {
			cancel()
			return ""
		},
	}).(Hovers)

	text, why, err := svc.LookupHover(ctx, Request{
		Pos:  &Pos{Path: "a.go", Line: 3, Col: 6},
		Seen: h2,
	})
	if !errors.Is(err, context.Canceled) || text != "" || why != "" {
		t.Fatalf("got text=%q why=%q err=%v, want context.Canceled", text, why, err)
	}
	if sends != 0 {
		t.Fatalf("sends = %d, want 0", sends)
	}
}
