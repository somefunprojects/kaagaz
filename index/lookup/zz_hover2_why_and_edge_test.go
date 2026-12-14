package lookup

// Review findings (hover plumbing r2, index/lookup):
//  1. service.LookupHover strips only s.root from err.Error() when building
//     why; an error carrying an absolute path outside s.root (home folder,
//     GOROOT, GOMODCACHE, or a temp directory) leaks that path verbatim in why.
//  2. service.LookupHover does not check ctx.Err() before checking last and
//     reading/hashing the file on disk, so an already-cancelled ctx returns
//     ("", "changed since walked", nil) instead of ctx.Err().

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZZHover2WhyLeaksOutsidePath(t *testing.T) {
	_, ws := newHoverTestRepo(t)
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret_home", "mod.go")
	svc := New(ws, errHoverer{err: fmt.Errorf("gopls: open %s: permission denied", outside)}).(Hovers)

	_, why, err := svc.LookupHover(context.Background(), Request{Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Seen: snap.Files["a.go"]})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if why == "not the text shown" || why == "changed since walked" {
		t.Fatalf("LookupHover did not reach Hoverer: why=%q", why)
	}
	if strings.Contains(why, "secret_home") || strings.Contains(why, string(filepath.Separator)) {
		t.Fatalf("SMALL (why path leak): LookupHover leaked outside path in why: %q", why)
	}
}

func TestZZHover2CancelledCtxReturnsChangedInsteadOfCanceled(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package p\n\nfunc F() { _ = 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(ws, instantHoverer{}).(Hovers)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, why, err := svc.LookupHover(ctx, Request{Pos: &Pos{Path: "a.go", Line: 3, Col: 6}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("SMALL (cancel): LookupHover on cancelled ctx returned why=%q err=%v; want context.Canceled", why, err)
	}
}
