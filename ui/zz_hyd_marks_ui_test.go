package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// TestZZHydUIFailSucceedFailWakesEachRun checks Claim (4): a background marks
// write that fails, then succeeds, then fails wakes the UI for each failing run
// so the status says "Review marks not saved".
func TestZZHydUIFailSucceedFailWakesEachRun(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only directory")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	stateDir := filepath.Join(dir, "state")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Seed marks.json so read+marshal takes a few ms before CreateTemp hits EACCES.
	marksPath := filepath.Join(stateDir, "marks.json")
	seed := reviewdoc.NewFileStore(marksPath)
	var bulk []reviewdoc.Mark
	for i := 0; i < 8000; i++ {
		bulk = append(bulk, reviewdoc.Mark{
			Scope:   "other-scope",
			Content: reviewdoc.ContentID{0x55, byte(i), byte(i >> 8), byte(i >> 16)},
			Title:   fmt.Sprintf("pkg/f%05d.go", i),
			At:      time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC),
		})
	}
	if err := seed.PutAll(bulk); err != nil {
		t.Fatal(err)
	}
	if err := seed.Flush(10 * time.Second); err != nil {
		t.Fatal(err)
	}

	l, err := OpenLoop(LoopOptions{
		Root: root, StateDir: stateDir,
		Open: Sample, Font: testFont(), ManualAgent: true, Strict: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		os.Chmod(stateDir, 0o700)
		l.Close()
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	}()

	if err := os.WriteFile(filepath.Join(root, Sample), []byte(SampleText+"\n// a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, l.W)
	s.settle()
	time.Sleep(350 * time.Millisecond)
	s.settle()

	snap := l.W.ReviewComposite()
	if snap.Doc == nil || len(snap.Doc.Items) == 0 {
		t.Fatal("premise: review has at least 1 item")
	}
	hd, ok := snap.Head(snap.Doc.Items[0].Content)
	if !ok {
		t.Fatal("premise: item head")
	}

	// 1. Fail
	if err := os.Chmod(stateDir, 0o500); err != nil {
		t.Fatal(err)
	}
	l.W.codeAction(s.h, hd, reviewcomp.ActMark)
	s.settle()
	if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
		_ = b.Flush(5 * time.Second)
	}
	s.frame()
	if !strings.Contains(l.W.msg, "Review marks not saved") {
		t.Fatalf("after 1st failure, strip msg = %q, want 'Review marks not saved'", l.W.msg)
	}

	// 2. Succeed
	if err := os.Chmod(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	l.W.msg = ""
	l.W.codeAction(s.h, hd, reviewcomp.ActMark)
	s.settle()
	if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
		if err := b.Flush(5 * time.Second); err != nil {
			t.Fatalf("2nd run Flush = %v, want nil", err)
		}
	}

	// 3. Fail again
	if err := os.Chmod(stateDir, 0o500); err != nil {
		t.Fatal(err)
	}
	// The wake is in place before the mark: a failing write that ends
	// after settle's last frame (Busy does not count the marks writer)
	// fires it, and only then is a frame painted. Installed after the
	// settle, as before 2026-12-07, a failure in that gap woke nobody
	// and the wait missed it under load.
	var woken atomic.Bool
	l.W.SetWake(func() { woken.Store(true) })
	l.W.codeAction(s.h, hd, reviewcomp.ActMark)
	s.settle()
	deadline := time.Now().Add(20 * time.Second) // settle's own limit on a loaded machine
	for !strings.Contains(l.W.msg, "Review marks not saved") && time.Now().Before(deadline) {
		if woken.Swap(false) {
			s.frame() // a frame only when woken: no wake, no message
			continue
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(l.W.msg, "Review marks not saved") {
		t.Fatalf("after 2nd failure run, strip msg=%q, want 'Review marks not saved'", l.W.msg)
	}
}

// TestZZHydCloseRacingMarksFailureWake checks Claim (4): Close racing with
// OnFailure wake does not panic or deadlock.
func TestZZHydCloseRacingMarksFailureWake(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only directory")
	}
	for iter := 0; iter < 5; iter++ {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		stateDir := filepath.Join(dir, "state")
		if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		l, err := OpenLoop(LoopOptions{
			Root: root, StateDir: stateDir,
			Open: Sample, Font: testFont(), ManualAgent: true, Strict: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		l.W.SetWake(func() {})
		if err := os.Chmod(stateDir, 0o500); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = l.W.cfg.Marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{byte(iter + 1)}})
		}()
		l.Close()
		wg.Wait()
		os.Chmod(stateDir, 0o700)
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			_ = b.Flush(5 * time.Second)
		}
	}
}
