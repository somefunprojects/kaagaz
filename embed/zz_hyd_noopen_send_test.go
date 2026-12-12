package embed

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

type noopenGatedStatStore struct {
	filestore.Store
	gate chan struct{}
	hook func(name string)
}

func (g *noopenGatedStatStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	if g.hook != nil {
		g.hook(name)
	}
	if g.gate != nil {
		select {
		case <-g.gate:
		case <-ctx.Done():
			return filestore.Identity{}, ctx.Err()
		}
	}
	return g.Store.Stat(ctx, name)
}

func TestZZHydNoOpenSendDuringInflightFailingOpen(t *testing.T) {
	root := localRoot(t)
	state := t.TempDir()

	// Seed StateDir with 1 draft comment and an empty session (no tabs to reopen).
	r0 := newRig(t, Options{Root: root, StateDir: state})
	r0.open("a.go", Lines{})
	r0.comment("a.go", Lines{From: 3, To: 3}, "old draft")
	r0.closeNow()
	if err := os.Remove(filepath.Join(state, "session.json")); err != nil {
		t.Fatal(err)
	}

	gate := make(chan struct{})
	statCalled := make(chan struct{}, 4)
	st := &noopenGatedStatStore{
		Store: newMemStore(map[string]string{
			filepath.Join(root, "a.go"): sample,
		}),
		gate: gate,
		hook: func(name string) {
			if filepath.Base(name) == "missing.go" {
				select {
				case statCalled <- struct{}{}:
				default:
				}
			}
		},
	}

	r := newRig(t, Options{Root: root, StateDir: state, Store: st})
	waitFor(t, "ready", func() bool {
		select {
		case <-r.ed.ready:
			return true
		default:
			return false
		}
	})

	if err := r.ed.Open("missing.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-statCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("Stat for missing.go not called")
	}

	// Host calls Send while Open("missing.go") is in flight.
	sendErr := r.ed.Send()
	close(gate)
	r.saw(EvOpenFailed)

	// Open an unrelated file later: the stale Send from the failed Open must NOT fire!
	if sendErr == nil {
		r.open("a.go", Lines{})
		time.Sleep(150 * time.Millisecond)
		if got := len(r.h.delivered()); got > 0 {
			t.Fatalf("stale Send queued during failed Open(\"missing.go\") fired later when a.go opened (%d deliveries)", got)
		}
		t.Fatal("Send during failing Open returned nil without delivering or returning ErrNoFileOpen")
	}
}

func TestZZHydNoOpenSendDuringReopenAllGone(t *testing.T) {
	root := localRoot(t)
	state := t.TempDir()
	gonePath := filepath.Join(root, "gone.go")
	if err := os.WriteFile(gonePath, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed StateDir with 1 draft comment and session.json referencing only gone.go.
	r0 := newRig(t, Options{Root: root, StateDir: state})
	r0.open("gone.go", Lines{})
	r0.comment("gone.go", Lines{From: 3, To: 3}, "old draft")
	r0.closeNow()
	if err := os.Remove(gonePath); err != nil {
		t.Fatal(err)
	}

	gate := make(chan struct{})
	statCalled := make(chan struct{}, 4)
	st := &noopenGatedStatStore{
		Store: newMemStore(map[string]string{
			filepath.Join(root, "a.go"): sample,
		}),
		gate: gate,
		hook: func(name string) {
			if filepath.Base(name) == "gone.go" {
				select {
				case statCalled <- struct{}{}:
				default:
				}
			}
		},
	}

	r := newRig(t, Options{Root: root, StateDir: state, Store: st})
	select {
	case <-statCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("reopen Stat for gone.go not called")
	}

	// Host calls Send while reopen is still checking gone.go (e.reopening == true).
	sendErr := r.ed.Send()
	close(gate)
	waitFor(t, "reopen finished", func() bool { return !r.ed.reopening.Load() })

	if sendErr == nil {
		r.open("a.go", Lines{})
		time.Sleep(150 * time.Millisecond)
		if got := len(r.h.delivered()); got > 0 {
			t.Fatalf("stale Send queued during reopen (whose tabs were all gone) fired later when a.go opened (%d deliveries)", got)
		}
		t.Fatal("Send during failing reopen returned nil without delivering or returning ErrNoFileOpen")
	}
}
