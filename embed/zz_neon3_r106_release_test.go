package embed

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// hungSecondReadStore hangs Read on a.go once armed (e.g. during FlightDiscard
// or FlightReload), ignoring ctx as a stalled host Store does.
type hungSecondReadStore struct {
	*memStore
	arm     atomic.Bool
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (s *hungSecondReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if s.arm.Load() && strings.HasSuffix(name, "/a.go") {
		s.once.Do(func() { close(s.entered) })
		<-s.release
	}
	return s.memStore.Read(ctx, name)
}

// TestZZNeon3R106StateDirAndBookReleaseDoNotWaitOnHungDiscardRead attacks:
// "StateDir and Book release never waits on the host's Store."
// When a document has FlightDiscard (or FlightReload) blocked in the host's
// Store.Read, CloseDiscard() calls ws.Close() -> t.doc.Close() -> d.WaitSave()
// (because Document.discardedSaveRunning only checks d.flight == FlightSave,
// which is never true once Discard retired the save and started FlightDiscard).
// So finish() blocks forever in ws.Close() before releasing StateDir and Book!
func TestZZNeon3R106StateDirAndBookReleaseDoNotWaitOnHungDiscardRead(t *testing.T) {
	deadbWatchdog(t, 30*time.Second, "StateDir/Book release with hung Store.Read in FlightDiscard")
	book := h11MemBook(t)
	dir := t.TempDir()
	st := &hungSecondReadStore{
		memStore: newMemStore(map[string]string{
			"/mem/ws/a.go": "package a\n",
		}),
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	t.Cleanup(func() {
		select {
		case <-st.release:
		default:
			close(st.release)
		}
	})

	old := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir, Book: book, CloseWait: 200 * time.Millisecond})
	old.open("a.go", Lines{From: 1, To: 1})
	old.typeOK("// edit\n")
	old.state("dirty", func(s State) bool { return s.Dirty })

	// Arm Store.Read to hang on the discard's reload, then trigger Discard.
	st.arm.Store(true)
	old.onWS(func(ws *ui.Workspace, _ port.Host) {
		ws.DocumentOf("a.go").Discard()
	})
	select {
	case <-st.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: FlightDiscard Read never entered store")
	}

	old.ed.CloseDiscard()
	<-old.ed.Done()

	// Next Editor on the same StateDir and Book must take ownership without
	// waiting on old's hung Store.Read.
	nu := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir, Book: book, CloseWait: 200 * time.Millisecond})
	holdsBook := func(e *Editor) bool {
		bookHolders.Lock()
		defer bookHolders.Unlock()
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.bookHold != nil && bookHolders.m[book] == e.bookHold
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) && !holdsBook(nu.ed) {
		time.Sleep(10 * time.Millisecond)
	}
	if !holdsBook(nu.ed) {
		t.Fatalf("Book release waited on the host's hung Store.Read in FlightDiscard: old still holds Book=%v, new holds Book=%v",
			holdsBook(old.ed), holdsBook(nu.ed))
	}
}
