package lookup

// Review findings in service.LookupHover (errors, nil Pos, path leak):
//  1. When Hoverer.Hover returns an error (such as goplsclient's positionToLSP
//     line-out-of-range / read error or a long gopls RPC error), LookupHover
//     returns strings.TrimPrefix(err.Error(), "gopls: ") verbatim in why with
//     no length cap (askGopls caps at 80 bytes), no display.SafeLine escaping,
//     and raw absolute OS file paths exposed.
//  2. LookupHover with r.Pos == nil returns ("", "no language server for this file", nil)
//     instead of ErrBadRequest (unlike Lookup for KindImpl).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

type errHoverer struct {
	err error
}

func (errHoverer) Definition(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, nil
}
func (errHoverer) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, nil
}
func (e errHoverer) Hover(context.Context, Loc, *workspace.Snapshot) (string, error) {
	return "", e.err
}

func newHoverTestRepo(t *testing.T) (string, *workspace.Workspace) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/p\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package p\n\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	return root, ws
}

func TestZZHoverWhyLeaksPathAndNoCap(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	longErr := fmt.Errorf("gopls: goplsclient: line 99 out of range for %q (%s)\x1b[31m", filepath.Join(root, "a.go"), strings.Repeat("x", 120))
	svc := New(ws, errHoverer{err: longErr}).(Hovers)

	_, why, err := svc.LookupHover(context.Background(), Request{Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Seen: snap.Files["a.go"]})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if why == "not the text shown" || why == "changed since walked" {
		t.Fatalf("LookupHover did not reach Hoverer: why=%q", why)
	}
	if len(why) > 80 || why != display.SafeLine(why) || strings.Contains(why, root) {
		t.Fatalf("SMALL (errors): LookupHover why uncapped (%d bytes), unescaped, or leaked absolute root %q: %q", len(why), root, why)
	}
}

func TestZZHoverNilPosReturnsBadRequest(t *testing.T) {
	_, ws := newHoverTestRepo(t)
	svc := New(ws, errHoverer{}).(Hovers)

	_, why, err := svc.LookupHover(context.Background(), Request{Pos: nil})
	if !errors.Is(err, ErrBadRequest) {
		t.Fatalf("SMALL (validation): LookupHover(Pos: nil) returned why=%q err=%v; want ErrBadRequest", why, err)
	}
}
