package embed

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// fableFullStore is a memStore whose writes fail once full is set (a disk
// that filled up, a directory an agent removed).
type fableFullStore struct {
	*memStore
	full chan struct{}
}

func (f *fableFullStore) Replace(ctx context.Context, name string, e filestore.Expect, hash filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	select {
	case <-f.full:
		return filestore.Result{}, errors.New("no space left on device")
	default:
	}
	return f.memStore.Replace(ctx, name, e, hash, b, o)
}

// rev-tabs-d (BIG by the letter, a corner, older than job D): Sleep
// "closes unless edits are unsaved", but its check is Document.Modified
// (ui.Workspace.UnsavedNow) while the close prompt's is Document.Unwritten:
// text whose save the person asked for and that did not land. An agent
// deletes a.go; the person presses cmd-S to keep the text the editor still
// shows; the save fails (the disk is full, the directory went too).
// cmd-Q would ask about a.go (R85b: MayClose is false). The host's Sleep
// closes instead: the only copy of the text is gone, nothing asked, and Err
// is nil.
func TestFableTabsDSleepAfterASaveThatDidNotLand(t *testing.T) {
	st := &fableFullStore{newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n"}), make(chan struct{})}
	r := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: filepath.Join(t.TempDir(), "state")})
	r.open("b.go", Lines{})
	r.open("a.go", Lines{})
	// the agent deletes a.go
	st.mu.Lock()
	delete(st.files, "/mem/ws/a.go")
	fns := append([]func(filestore.Identity){}, st.watch["/mem/ws/a.go"]...)
	st.mu.Unlock()
	for _, fn := range fns {
		go fn(filestore.Identity{})
	}
	close(st.full)
	time.Sleep(300 * time.Millisecond)
	r.sf.chord('S', port.ModCmd) // the person: keep it
	var mayClose bool
	waitFor(t, "the save to end", func() bool {
		busy := false
		r.sf.on(func(port.Client, port.Host) {
			ws := r.ed.cl.ws.Load()
			busy = ws.Document().Busy()
			mayClose = ws.MayClose()
			if !mayClose {
				ws.Event(nopHost{}, port.KeyEvent{Key: port.KeyEscape}) // esc: keep editing
			}
		})
		return !busy
	})
	if st.get("/mem/ws/a.go") != "" {
		t.Skip("the save landed: a.go is on disk again, nothing to lose")
	}
	if mayClose {
		t.Skip("the program's close would not ask either: not unsaved by R85b's own rule")
	}
	// a.go is not on disk, its text is only in the editor, and cmd-Q asks.
	if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) {
		<-r.ed.Done()
		t.Fatalf("Sleep closed (%v, Err %v) with a.go's text in no file: cmd-Q asks about it, Sleep must refuse; on disk %q", err, r.ed.Err(), st.get("/mem/ws/a.go"))
	}
}
