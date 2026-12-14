package lookup

// Passing guard tests for hover send on a rest, restated for the content-hash
// hover contract (Seen).
//
// Retired from this file (name check deleted by the content-hash contract):
//   - TestZZRev2HoverFirstLegChecksName
//   - TestZZRev2HoverNameCheckEdgeCases

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZRev2HoverChangedBetweenRefreshAndAnswerRefused guards that when a.go
// changes on disk between leg 2's Refresh and HoverSend returning (even keeping
// the same identifier name at the same position under a shadowing declaration),
// last.Unchanged(at.Path) catches it and refuses "changed since walked".
func TestZZRev2HoverChangedBetweenRefreshAndAnswerRefused(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	aPath := filepath.Join(root, "a.go")
	v1 := "package p\n\nfunc Hello() int { return 1 }\n\nfunc f() {\n\t_ = Hello()\n}\n"
	v2 := "package p\n\n// updated\nfunc Hello() int { return 2 }\n\nfunc f() {\n\t_ = Hello()\n}\n"
	v3 := "package p\n\n// updated\nfunc Hello() int { return 2 }\n\nfunc f(Hello string) {\n\t_ = Hello\n}\n"
	if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	svc := New(ws, snapHoverSender{
		hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
			return "", &NotAsIs{Why: "other"}
		},
		hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
			if err := os.WriteFile(aPath, []byte(v3), 0o644); err != nil {
				t.Fatal(err)
			}
			return "func param Hello string", nil
		},
	}).(Hovers)

	if err := os.WriteFile(aPath, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	text, why, err := svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 7, Col: 6},
		Seen: workspace.Blob(sha256.Sum256([]byte(v2))),
	})
	if err != nil || text != "" || why != "changed since walked" {
		t.Fatalf("changed between Refresh and answer: got text=%q why=%q err=%v, want refused %q", text, why, err, "changed since walked")
	}
}
