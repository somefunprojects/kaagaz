// Promise 4: Done never waits on a host callback, a Deliver, or a host Store
// (ruling R105: release never waits on a host callback).
package embed

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type neonStuckCancelStore struct {
	filestore.Store
	entered chan struct{}
	once    sync.Once
	release chan struct{}
}

func (s *neonStuckCancelStore) Watch(name string, fn func(filestore.Identity)) (func(), error) {
	cancel, err := s.Store.Watch(name, fn)
	if err != nil {
		return nil, err
	}
	return func() {
		s.once.Do(func() { close(s.entered) })
		<-s.release
		if cancel != nil {
			cancel()
		}
	}, nil
}

// TestZZNeonDoneNeverWaitsOnHostStore checks Promise 4: mirroring
// TestStage0DoneNeverWaitsOnADeliver (CloseWait 200 ms), a host Store whose
// Read or Watch cancel hangs must not block Close's release of StateDir or
// hold up Done for CloseWait + releaseWait.
func TestZZNeonDoneNeverWaitsOnHostStore(t *testing.T) {
	t.Run("stuck_Read", func(t *testing.T) {
		loadbudget.Watch(t)
		dir := filepath.Join(t.TempDir(), "state")
		release := make(chan struct{})
		var once sync.Once
		let := func() { once.Do(func() { close(release) }) }
		t.Cleanup(let)

		st := &stuckReadStore{
			Store:   newMemStore(map[string]string{"/ws/a.go": sample, "/ws/b.go": sample}),
			name:    "/ws/b.go",
			entered: make(chan struct{}),
			release: release,
		}
		m := &fakeMaker{}
		ed, err := newEditor(Options{Root: "/ws", Store: st, StateDir: dir, CloseWait: 200 * time.Millisecond}, m.make)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			let()
			ed.CloseDiscard()
			<-ed.Done()
		})
		if err := ed.Attach(1); err != nil {
			t.Fatal(err)
		}
		if err := ed.Open("a.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "a.go shown", func() bool { return ed.State().Path == "a.go" })
		if err := ed.Open("b.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-st.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: stuck Store.Read never began")
		}

		t0 := time.Now()
		closeOK(t, ed)
		select {
		case <-ed.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("Done never closed")
		}
		el := time.Since(t0)
		select {
		case <-ed.released:
		default:
			t.Errorf("StateDir was not released at Done (waited %v): release waited on hung host Store.Read (R105)", el)
		}
		if el > loadbudget.Budget(200*time.Millisecond+releaseWait/2) {
			t.Errorf("Done waited %v on a hung host Store.Read (CloseWait 200ms); Promise 4 says Done never waits on a host Store", el)
		}
	})

	t.Run("stuck_Watch_cancel", func(t *testing.T) {
		loadbudget.Watch(t)
		dir := filepath.Join(t.TempDir(), "state")
		release := make(chan struct{})
		var once sync.Once
		let := func() { once.Do(func() { close(release) }) }
		t.Cleanup(let)

		st := &neonStuckCancelStore{
			Store:   newMemStore(map[string]string{"/ws/a.go": sample}),
			entered: make(chan struct{}),
			release: release,
		}
		m := &fakeMaker{}
		ed, err := newEditor(Options{Root: "/ws", Store: st, StateDir: dir, CloseWait: 200 * time.Millisecond}, m.make)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			let()
			ed.CloseDiscard()
			<-ed.Done()
		})
		if err := ed.Attach(1); err != nil {
			t.Fatal(err)
		}
		if err := ed.Open("a.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "a.go shown", func() bool { return ed.State().Path == "a.go" })

		t0 := time.Now()
		closeOK(t, ed)
		select {
		case <-st.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: Watch cancel never called")
		}
		select {
		case <-ed.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("Done never closed")
		}
		el := time.Since(t0)
		select {
		case <-ed.released:
		default:
			t.Errorf("StateDir was not released at Done (waited %v): release waited on hung host Store Watch cancel (R105)", el)
		}
		if el > loadbudget.Budget(200*time.Millisecond+releaseWait/2) {
			t.Errorf("Done waited %v on a hung host Store Watch cancel (CloseWait 200ms); Promise 4 says Done never waits on a host Store", el)
		}
	})
}
