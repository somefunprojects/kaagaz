package front

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// R100 (front's ruling): a panic on a goroutine of the lookups service
// marks it dead for the process: every handle (every editor's) is told
// StatusDead, questions are refused with ErrDead at once (no hang), a
// handle's Release and the front's Shutdown return, and Shared gives the
// next editor a fresh Front.
func TestPanicMarksLookupsDead(t *testing.T) {
	loadbudget.Watch(t)
	lockDir := t.TempDir()
	fr := Shared(Options{LockDir: lockDir, Binary: "/nonexistent/gopls"})
	var mu sync.Mutex
	got := map[int][]Status{}
	notify := func(i int) func(Status) {
		return func(s Status) { mu.Lock(); got[i] = append(got[i], s); mu.Unlock() }
	}
	h1 := fr.Handle(t.TempDir(), ModeGopls, notify(1))
	h2 := fr.Handle(t.TempDir(), ModeGopls, notify(2))

	if !fr.goBg(func() { panic("lookups background bug") }) {
		t.Fatal("setup: the job did not start")
	}
	dead := func(i int) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, s := range got[i] {
			if s == StatusDead {
				return true
			}
		}
		return false
	}
	for end := time.Now().Add(5 * time.Second); !(dead(1) && dead(2)); {
		if time.Now().After(end) {
			t.Fatalf("handles not told StatusDead: %v", got)
		}
		time.Sleep(5 * time.Millisecond)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	_, err := h1.Definition(ctx, lookup.Loc{Path: "/x/a.go", Line: 1, Col: 1}, nil)
	if !errors.Is(err, ErrDead) && !errors.Is(err, lookup.ErrBadRequest) {
		t.Fatalf("a question after the death: %v, want refused", err)
	}
	if err := fr.usable(); !errors.Is(err, ErrDead) {
		t.Fatalf("usable after the death: %v, want ErrDead", err)
	}
	h1.Release()
	h2.Release()
	if err := fr.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Logf("Shutdown: %v", err)
	}
	if time.Since(start) > loadbudget.Budget(3*time.Second) {
		t.Fatalf("a question, Release and Shutdown on a dead front took %v", time.Since(start))
	}
	if next := Shared(Options{LockDir: lockDir, Binary: "/nonexistent/gopls"}); next == fr || next.dead.Load() != nil {
		t.Fatal("Shared gave the next editor the dead front")
	}
}
