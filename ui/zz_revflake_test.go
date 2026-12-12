package ui

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Reviewer (rev-be-flake) attacks on be-flake: "a superseded open is not
// shown but still becomes a tab" (ui/DECISIONS.md, "Order fixed, and no
// open lost") and the strip's order when such a tab lands mid-strip.

// zzFlakeStatStore gates Stat of chosen files (until the gate opens or the
// caller's context ends, as a real store's Stat does).
type zzFlakeStatStore struct {
	*gateStore
	smu    sync.Mutex
	sgate  map[string]chan struct{}
	inStat chan string
}

func (s *zzFlakeStatStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	s.smu.Lock()
	g := s.sgate[name]
	s.smu.Unlock()
	if g != nil {
		select {
		case s.inStat <- name:
		default:
		}
		select {
		case <-g:
		case <-ctx.Done():
			return filestore.Identity{}, ctx.Err()
		}
	}
	return s.gateStore.Stat(ctx, name)
}

func zzStatGatedWorkspace(t *testing.T, files map[string]string) (*Workspace, *zzFlakeStatStore, *surface) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newMemStore(map[string]string{})
	m.noWatch = true
	for k, v := range files {
		p := filepath.Join(root, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
		m.set(p, v)
	}
	g := &zzFlakeStatStore{gateStore: newGateStore(m), sgate: map[string]chan struct{}{}, inStat: make(chan string, 16)}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{Root: root, Store: g, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	return w, g, newSurface(t, w)
}
