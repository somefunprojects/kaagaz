package embed

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// hookStore wraps memStore with an optional Replace hook.
type hookStore struct {
	*memStore
	mu        sync.Mutex
	onReplace func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error)
}

func (s *hookStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	fn := s.onReplace
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, name, expect, h, content, o)
	}
	return s.memStore.Replace(ctx, name, expect, h, content, o)
}

// Finding 1a: a hung save in flight on one file (a.go) must not prevent Close
// from saving another dirty file (b.go) whose store is healthy.
func TestZZNeonCloseHungSaveDoesNotStarveOtherDirtyFile(t *testing.T) {
	base := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
		"/mem/ws/b.go": "package b\n\nvar B = 1\n",
	})
	aEntered := make(chan struct{}, 1)
	releaseA := make(chan struct{})
	defer close(releaseA)

	st := &hookStore{
		memStore: base,
		onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
			if strings.HasSuffix(name, "/a.go") {
				select {
				case aEntered <- struct{}{}:
				default:
				}
				<-releaseA
			}
			return base.Replace(ctx, name, expect, h, content, o)
		},
	}

	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 250 * time.Millisecond})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// edit a\n")
	r.state("a dirty", func(s State) bool { return s.Dirty })

	// Start a hung save of a.go before editing b.go.
	r.sf.spec("cmd-S")
	select {
	case <-aEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("a.go save never started")
	}

	r.open("b.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// edit b\n")
	r.state("both dirty", func(s State) bool { return s.Unsaved == 2 })

	rep := r.saveAllClose() // R95: SaveAll, then Close

	if got := base.get("/mem/ws/b.go"); !strings.Contains(got, "// edit b\n") {
		t.Fatalf("b.go was not saved because a.go's in-flight save blocked startSaves: %q (Unsaved=%v, Err=%v)", got, rep.unsaved, rep.err)
	}
	if slices.Contains(rep.unsaved, "b.go") {
		t.Fatalf("b.go was saved yet Unsaved() still names it: %v", rep.unsaved)
	}
}

// Finding 1b: when a.go saves cleanly and z.go has a hung save in flight,
// Close must not report a.go in Unsaved() or Unknown().
func TestZZNeonCloseFastFileNotReportedUnsavedWhenLaterFileHangs(t *testing.T) {
	base := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
		"/mem/ws/z.go": "package z\n\nvar Z = 1\n",
	})
	zEntered := make(chan struct{}, 1)
	releaseZ := make(chan struct{})
	defer close(releaseZ)

	st := &hookStore{
		memStore: base,
		onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
			if strings.HasSuffix(name, "/z.go") {
				select {
				case zEntered <- struct{}{}:
				default:
				}
				<-releaseZ
			}
			return base.Replace(ctx, name, expect, h, content, o)
		},
	}

	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 250 * time.Millisecond})
	r.open("z.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// edit z\n")
	r.state("z dirty", func(s State) bool { return s.Dirty })
	r.sf.spec("cmd-S")
	select {
	case <-zEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("z.go save never started")
	}

	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// edit a\n")
	r.state("both dirty", func(s State) bool { return s.Unsaved == 2 })

	rep := r.saveAllClose() // R95: SaveAll, then Close

	if got := base.get("/mem/ws/a.go"); !strings.Contains(got, "// edit a\n") {
		t.Fatalf("premise: a.go was not saved: %q", got)
	}
	if slices.Contains(rep.unsaved, "a.go") || slices.Contains(rep.unknown, "a.go") {
		t.Fatalf("a.go saved cleanly yet Unsaved=%v Unknown=%v Err=%v", rep.unsaved, rep.unknown, rep.err)
	}
}

// Finding 3: a save in flight on an unmodified file (e.g. cmd-S on a file whose
// write fails) must block Sleep and, if it fails during Close, be named in
// Unsaved() with Err() wrapping ErrUnsaved.
func TestZZNeonCloseFailedInFlightSaveOfUnmodifiedFileReported(t *testing.T) {
	base := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
	})
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(release) })

	st := &hookStore{
		memStore: base,
		onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return filestore.Result{}, errors.New("disk refuses a.go")
		},
	}

	r := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: t.TempDir()})
	r.open("a.go", Lines{From: 1, To: 1})
	r.settle()

	// Unmodified file, explicit cmd-S in flight.
	r.sf.spec("cmd-S")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight save never started")
	}

	// Sleep must not succeed while a save is still in flight (and about to fail).
	err := r.ed.Sleep()
	relOnce.Do(func() { close(release) })
	if err == nil {
		<-r.ed.Done()
		if !slices.Contains(r.ed.Unsaved(), "a.go") || !errors.Is(r.ed.Err(), ErrUnsaved) {
			t.Fatalf("Sleep succeeded with an in-flight save that then failed, yet Unsaved=%v Err=%v", r.ed.Unsaved(), r.ed.Err())
		}
		t.Fatalf("Sleep succeeded while a.go's save was still in flight")
	}
	if !errors.Is(err, ErrNotAsleep) {
		t.Fatalf("Sleep returned unexpected error: %v", err)
	}
}

// Finding 3b: Close with an in-flight save of an unmodified file that fails
// after ws.Dirty() runs settles with empty Unsaved() and Err() == nil, silently
// hiding the failed save.
func TestZZNeonCloseFailedInFlightSaveOfUnmodifiedFileSilent(t *testing.T) {
	base := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
	})
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(release) })

	st := &hookStore{
		memStore: base,
		onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return filestore.Result{}, errors.New("disk refuses a.go")
		},
	}

	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 2 * time.Second})
	r.open("a.go", Lines{From: 1, To: 1})
	r.settle()

	r.sf.spec("cmd-S")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight save never started")
	}

	done := make(chan r95Report, 1)
	go func() { done <- r.saveAllClose() }() // R95: SaveAll, then Close
	time.Sleep(50 * time.Millisecond)        // SaveAll waits for the save in flight
	relOnce.Do(func() { close(release) })
	rep := <-done

	if !slices.Contains(rep.unsaved, "a.go") || !errors.Is(rep.err, ErrUnsaved) {
		t.Fatalf("failed in-flight save of a.go was silently dropped by Close: Unsaved=%v Err=%v", rep.unsaved, rep.err)
	}
}
