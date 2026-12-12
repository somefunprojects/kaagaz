package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
)

func newZZHydLoop(t *testing.T) (*Loop, string) {
	t.Helper()
	dir := t.TempDir()
	real := filepath.Join(dir, "ws")
	commit, err := NewScratchWorkspace(real, map[string]string{
		"a.go":     "package main\n\nfunc main() {}\n",
		"pkg/b.go": "package pkg\n\nvar b = 1\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{
		Root:        real,
		StateDir:    filepath.Join(dir, "state"),
		Base:        commit,
		Open:        "a.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l, real
}

// TestZZHydR102NamesOffGoroutineEventBreaksLaterLoadAndRel: an event sent
// from a non-UI goroutine permanently marks that goroutine as uiG, so
// subsequent off-UI work on that same goroutine (Load, or rel via Opening.For
// on an external symlink into the root) falsely thinks it is on the UI
// goroutine and refuses with ErrOnUIGoroutine or skips disk resolution.
func TestZZHydR102NamesOffGoroutineEventBreaksLaterLoadAndRel(t *testing.T) {
	l, real := newZZHydLoop(t)
	s := newSurface(t, l.W) // establish test goroutine as the host UI goroutine

	extDir := t.TempDir()
	extLink := filepath.Join(extDir, "link")
	if err := os.Symlink(real, extLink); err != nil {
		t.Skip(err)
	}

	t.Run("Load", func(t *testing.T) {
		ch := make(chan error, 1)
		go func() {
			l.W.Event(s.h, port.FocusEvent{Focused: true})
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			ch <- l.W.Load(ctx, "pkg/b.go")
		}()
		if err := <-ch; errors.Is(err, ErrOnUIGoroutine) {
			t.Fatalf("off-UI Load after Event on same goroutine returned ErrOnUIGoroutine: %v", err)
		}
	})

	t.Run("OpeningForSymlink", func(t *testing.T) {
		ch := make(chan error, 1)
		go func() {
			l.W.Event(s.h, port.FocusEvent{Focused: true})
			o := l.W.Place()
			defer o.End()
			ch <- o.For(filepath.Join(extLink, "pkg", "b.go"))
		}()
		if err := <-ch; err != nil {
			t.Fatalf("off-UI Opening.For on external symlink into root failed (took relNow instead of relDisk): %v", err)
		}
	})
}

// TestZZHydR102NamesHostCallOutsideFrameTouchesDiskAfterOtherGoroutineEvent:
// after a non-UI goroutine sends an event, uiG points to that goroutine;
// host-thread calls outside Frame/Event (Open, DocumentOf, CheckDisk) then
// see onUI()==false on the real host thread and call relDisk on the host
// thread, hitting diskguard.
func TestZZHydR102NamesHostCallOutsideFrameTouchesDiskAfterOtherGoroutineEvent(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("diskguard not armed")
	}
	l, _ := newZZHydLoop(t)
	s := newSurface(t, l.W) // establish this goroutine as UI goroutine
	s.settle()

	done := make(chan struct{})
	go func() {
		defer close(done)
		l.W.Event(s.h, port.FocusEvent{Focused: true})
	}()
	<-done

	diskguard.Take()
	leave := diskguard.UI("host")
	err := l.W.Open(s.h, "pkg/b.go", nil)
	_ = l.W.DocumentOf("pkg/b.go")
	l.W.CheckDisk("pkg/b.go")
	leave()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, h := range diskguard.Take() {
		if !h.Allowed {
			t.Fatalf("host-thread call outside Frame/Event touched disk after other-goroutine Event: %s %s %s\n%s", h.In, h.Op, h.Path, h.Stack)
		}
	}
}

// TestZZHydR102NamesHostCallBeforeFirstFrameTouchesDisk: before any Frame or
// Event has run, uiG is 0, so a host-thread call like Open or DocumentOf
// calls relDisk and touches the filesystem on the host thread.
func TestZZHydR102NamesHostCallBeforeFirstFrameTouchesDisk(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("diskguard not armed")
	}
	l, _ := newZZHydLoop(t)
	l.W.SetWake(func() {})

	diskguard.Take()
	leave := diskguard.UI("host")
	err := l.W.Open(nopHost{}, "pkg/b.go", nil)
	leave()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, h := range diskguard.Take() {
		if !h.Allowed {
			t.Fatalf("host-thread Open before first Frame touched disk: %s %s %s\n%s", h.In, h.Op, h.Path, h.Stack)
		}
	}
}
