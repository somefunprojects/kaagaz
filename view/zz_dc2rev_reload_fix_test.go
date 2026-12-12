package view

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type dc2RevHookStore struct {
	filestore.Local
	onRead func()
}

func (s *dc2RevHookStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	data, id, err := s.Local.Read(ctx, name)
	if s.onRead != nil {
		s.onRead()
	}
	return data, id, err
}

// SMALL (view/document.go:1749): reloadFn reads d.Buf.Snapshot().ReadOnly()
// outside b.mu to choose between ReloadReadOnly and Apply. If Fix() / SetFixed
// lands between line 1749 and line 1810 (d.Buf.Apply), reloadFn takes the
// editable Apply branch, gets ErrReadOnly, leaves stale text, and sets
// Status() to SaveFailed ("buffer: read-only") instead of reloading via
// ReloadReadOnly as a fixed document does.
func TestZZDC2RevReloadRacesFix(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "a.go")
	if err := os.WriteFile(p, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := &dc2RevHookStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	if err := os.WriteFile(p, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pause reloadFn deterministically after view/document.go:1749 (readOnly
	// check) and before line 1810 (d.Buf.Apply) by holding d.mu across
	// d.bringing(text) once reloadRead's Store.Read completes.
	var once sync.Once
	readDone := make(chan struct{})
	released := make(chan struct{})
	st.onRead = func() {
		once.Do(func() {
			close(readDone)
			<-released
		})
	}

	if err := d.TryReload(); err != nil {
		t.Fatalf("TryReload: %v", err)
	}

	<-readDone
	d.mu.Lock()
	close(released)
	// Wait until reloadFn has passed line 1749 (ReadOnly() == false) and
	// incremented d.reloads at line 1761, right before blocking on d.mu in
	// d.bringing(text) at line 1763.
	deadline := time.Now().Add(5 * time.Second)
	for d.reloads.Load() == 0 {
		if time.Now().After(deadline) {
			d.mu.Unlock()
			t.Fatal("premise: reloadFn never reached d.reloads.Add(1)")
		}
		time.Sleep(time.Millisecond)
	}
	d.fixedWhy = "read-only"
	d.Buf.Fix()
	d.mu.Unlock()

	d.WaitSave()

	snap := d.Buf.Snapshot()
	if !snap.Fixed() {
		t.Fatalf("document lost Fixed(): fixed=%v", snap.Fixed())
	}
	stState, stWhy := d.Status()
	if snap.Text().String() != "v2\n" || stState == SaveFailed {
		t.Fatalf("reload racing Fix failed instead of using ReloadReadOnly: text=%q (want %q), status=(%v, %q)",
			snap.Text().String(), "v2\n", stState, stWhy)
	}
}
