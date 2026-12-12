package server

// A remote client of a server whose repo's gopls another process holds
// (R49a, held here by the test's own flock on the hashed lock file): its
// definition answers from the index by name; once the lock is let go, the
// next question takes it and asks gopls.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZElsewhereRemoteDef(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	installZZR2FakeGoplsErr(t, "the fake answers this")
	repo := zzFeedRepo(t, []string{"fa"})
	lockDir := t.TempDir()
	ws, err := workspace.Open(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte(ws.ID().Common)) // lookup/front lockPath, as another process takes it
	held, err := os.OpenFile(filepath.Join(lockDir, fmt.Sprintf("lookup-%x.lock", h[:8])), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Root: repo, WorkspaceID: "ws-zz-elsewhere", LockDir: lockDir, LookupMode: front.ModeGopls, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	at := remote.LookupAtReq{Kind: remote.LookupKindDef, Path: "fa.go", Line: 3, Col: 6, Name: "Foofa"}
	got := zzAtRaw(t, ctx, s, at)
	if got.Layer != wire.LayerIndex || got.Fallback != lookup.ErrElsewhere.Error() || hitsAt(got) != "fa.go:3:6" {
		t.Fatalf("held elsewhere: %+v", got)
	}
	held.Close() // the other process exits
	got = zzAtRaw(t, ctx, s, at)
	if got.Layer != wire.LayerGopls || !strings.HasPrefix(got.Fallback, "gopls error: ") || !strings.HasSuffix(got.Fallback, "the fake answers this") {
		t.Fatalf("after it left: %+v", got)
	}
}

func hitsAt(v wire.LookupResult) string {
	s := ""
	for _, g := range v.Groups {
		for _, h := range g.Hits {
			s += fmt.Sprintf("%s:%d:%d ", h.Path, h.Line, h.Col)
		}
	}
	return s[:max(0, len(s)-1)]
}
