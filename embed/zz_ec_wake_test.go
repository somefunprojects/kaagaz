package embed

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type ecSlowStatStore struct {
	filestore.Store
	statEntered chan struct{}
	releaseStat chan struct{}
}

func (s *ecSlowStatStore) Stat(ctx context.Context, path string) (filestore.Identity, error) {
	select {
	case s.statEntered <- struct{}{}:
	default:
	}
	select {
	case <-s.releaseStat:
	case <-ctx.Done():
		return filestore.Identity{}, ctx.Err()
	}
	return s.Store.Stat(ctx, path)
}

// BIG: On first attach with an Open called right after New (no StateDir / no
// Reserve), makeWorkspace installs ui.NewEmpty with empty w.kept and puts the
// early Open in w.places (not w.flights). While e.open is still inside
// Store.Stat, emptyUp() returns true and flashes the empty state for frames
// before the file's read even starts.
func TestZZEC_FirstAttachEarlyOpenFlashesEmptyState(t *testing.T) {
	root := localRoot(t)
	ss := &ecSlowStatStore{
		Store:       filestore.Local{Poll: 300 * time.Millisecond},
		statEntered: make(chan struct{}, 1),
		releaseStat: make(chan struct{}),
	}
	r := newRig(t, Options{Root: root, Store: ss})
	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ss.statEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("Open never reached Stat")
	}

	// Wait briefly for workspace + topKnown to be ready while Stat is still blocked.
	seen := 0
	for range 20 {
		r.onWS(func(ws *ui.Workspace, _ port.Host) {
			if ws.EmptyShown() {
				seen++
			}
		})
		if seen > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(ss.releaseStat)
	waitFor(t, "a.go opened", func() bool {
		has := false
		r.onWS(func(ws *ui.Workspace, _ port.Host) { has = ws.HasFile() })
		return has
	})
	if seen > 0 {
		t.Fatalf("empty state showed (%d checks) on first attach while an early Open was pending Stat", seen)
	}
}
