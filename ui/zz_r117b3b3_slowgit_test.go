package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// R117 B 3b step 6 review (front's ruling 4, R103 p3): with git itself
// slow (a fake git on PATH that sleeps before running the real one), the
// tick-time and focus re-lists never make a tick wait or refuse it, and
// they do not pile up: at most one look runs at a time, and many asks
// while it runs make at most one more. KEEP.
func TestZZR117b3b3SlowGitNeverHoldsATickAndLooksDoNotPileUp(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	commit, err := NewScratchWorkspace(root, map[string]string{"a.go": "package a\n\nconst A = 1\n", "b.go": "package a\n\nconst B = 1\n", "c.go": "package a\n\nconst C = 1\n"})
	if err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "a.go", "package a\n\nconst A = 2\n")
	fcWrite(t, root, "b.go", "package a\n\nconst B = 2\n")
	fcWrite(t, root, "c.go", "package a\n\nconst C = 2\n")
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: commit, Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	w := l.W
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if w.rv.shown == nil || len(w.rv.shown.Items) < 3 {
		t.Fatalf("premise: the review did not load three items: %q", w.Message())
	}

	// from here on every git the re-list starts sleeps 1 s first
	bin := filepath.Join(dir, "slowbin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nsleep 1\nexec "+realGit+" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	orig := reviewMoved
	var mu sync.Mutex
	running, most, looks := 0, 0, 0
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		mu.Lock()
		running++
		looks++
		most = max(most, running)
		mu.Unlock()
		defer func() { mu.Lock(); running--; mu.Unlock() }()
		return orig(ctx, cs)
	}
	t.Cleanup(func() { reviewMoved = orig })

	items := w.rv.shown.Items
	t0 := time.Now()
	for i := 0; i < 3; i++ {
		w.markMany(items[i:i+1], items[i].Header.Title)
		w.lookAtTree() // focus
		w.lookAtTree()
	}
	if d := time.Since(t0); d > 500*time.Millisecond {
		t.Errorf("three ticks and six focus looks took %v with git slow: they waited", d)
	}
	for _, it := range w.rv.shown.Items[:3] {
		if it.State != reviewdoc.Reviewed {
			t.Errorf("%s not ticked while git is slow (refused?): %q", it.Header.Title, w.Message())
		}
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		s.frame()
		mu.Lock()
		idle := running == 0 && !w.rv.looking
		mu.Unlock()
		if idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the looks did not end in 90 s (running %d, looks %d)", running, looks)
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if most > 1 {
		t.Errorf("%d looks ran at once", most)
	}
	if looks > 2 {
		t.Errorf("nine asks made %d looks, want at most 2 (one running, one more)", looks)
	}
	if looks == 0 {
		t.Errorf("premise: no look ran")
	}
}
