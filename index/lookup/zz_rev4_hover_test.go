package lookup

// Round-4 review failing tests for hover hash send (25fd34b12) in index/lookup.
//
// Findings:
//  1. TestZZRev4HoverLeg1DiskChangeDuringCallWalksOnLeg2 (SMALL; does not fail
//     on editor, which has no leg 2): when disk changes during leg 1's Hover
//     call on an unreloaded tab (last.Files[path] == Seen), line 407 returns
//     "changed since walked", which LookupHover's string check at line 352
//     treats as a leg-2 trigger, walking the whole tree (ws.Refresh) even
//     though the tab was never reloaded.
//  2. TestZZRev4HoverLeg1ErrorTextTriggersLeg2WalkAndSend (SMALL; does not
//     fail on editor, which has no leg 2): when leg 1's Hover returns a plain
//     non-NotAsIs error whose sanitized prefix is "other" or "changed since
//     walked", LookupHover's string check at line 352 mistakes it for a leg-2
//     trigger and walks and calls HoverSend.

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZRev4HoverLeg1DiskChangeDuringCallWalksOnLeg2 (SMALL; passes on editor):
// disk changes during leg 1's Hover while Seen still matches Last (unreloaded
// tab); LookupHover must refuse with 0 walks and 0 sends, not enter leg 2 and
// walk the tree.
func TestZZRev4HoverLeg1DiskChangeDuringCallWalksOnLeg2(t *testing.T) {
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
	h1 := workspace.Blob(sha256.Sum256([]byte(v1)))

	sends := 0
	svc := New(ws, snapHoverSender{
		hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
			// Agent overwrites a.go on disk while leg 1's Hover is in flight.
			if err := os.WriteFile(aPath, []byte(v2), 0o644); err != nil {
				return "", err
			}
			return "func F() int", nil
		},
		hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
			sends++
			return "func F() string", nil
		},
	}).(Hovers)

	walks0 := ws.Stats().Refreshes
	text, why, err := svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 3, Col: 6},
		Seen: h1,
	})
	walks := ws.Stats().Refreshes - walks0
	if err != nil || text != "" {
		t.Fatalf("unexpected answer: text=%q why=%q err=%v", text, why, err)
	}
	if walks != 0 || sends != 0 {
		t.Fatalf("SMALL (leg 1 post-call !Unchanged triggered leg 2 walk on unreloaded tab): walks=%d sends=%d why=%q; want 0 walks, 0 sends", walks, sends, why)
	}
}

// TestZZRev4HoverLeg1ErrorTextTriggersLeg2WalkAndSend (SMALL; passes on
// editor): a non-NotAsIs error from leg 1 whose sanitized text happens to be
// "other" or "changed since walked" must not be mistaken by LookupHover's
// string dispatch for a leg-2 retry.
func TestZZRev4HoverLeg1ErrorTextTriggersLeg2WalkAndSend(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	aPath := filepath.Join(root, "a.go")
	v1 := "package p\n\nfunc F() int { return 1 }\n"
	if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	h1 := workspace.Blob(sha256.Sum256([]byte(v1)))

	for _, errMsg := range []string{"other/internal", "changed since walked"} {
		t.Run(errMsg, func(t *testing.T) {
			sends := 0
			svc := New(ws, snapHoverSender{
				hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
					return "", errors.New(errMsg)
				},
				hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
					sends++
					return "func F() int", nil
				},
			}).(Hovers)

			walks0 := ws.Stats().Refreshes
			text, why, err := svc.LookupHover(context.Background(), Request{
				Pos:  &Pos{Path: "a.go", Line: 3, Col: 6},
				Seen: h1,
			})
			walks := ws.Stats().Refreshes - walks0
			if walks != 0 || sends != 0 || text != "" {
				t.Fatalf("SMALL (leg 1 plain error %q triggered leg 2): walks=%d sends=%d text=%q why=%q err=%v; want 0 walks, 0 sends, empty text",
					errMsg, walks, sends, text, why, err)
			}
		})
	}
}
