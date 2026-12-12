// Promise 5: A second editor opened on the same StateDir after the first's Done
// (New after Close, New after Sleep) never sees the first one's writes land
// later, and does not wait for the first one's drain on the main thread.
package embed

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// TestZZNeonDoneNewAfterDoneDoesNotWaitOnStuckFirst checks Promise 5: when the
// first editor's Close (or Sleep) had a stuck Store read so Done closed at
// CloseWait + 2 s while the stuck read is still blocked, opening a second
// editor on the same StateDir AFTER the first's Done must not wait on the main
// thread (handNow = 1 s) for the first editor's stuck drain.
func TestZZNeonDoneNewAfterDoneDoesNotWaitOnStuckFirst(t *testing.T) {
	for _, how := range []string{"Close", "Sleep"} {
		t.Run(how, func(t *testing.T) {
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
			ed1, err := newEditor(Options{Root: "/ws", Store: st, StateDir: dir, CloseWait: 50 * time.Millisecond}, m.make)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				let()
				ed1.CloseDiscard()
				<-ed1.Done()
			})
			if err := ed1.Attach(1); err != nil {
				t.Fatal(err)
			}
			if err := ed1.Open("a.go", Lines{}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "a.go shown", func() bool { return ed1.State().Path == "a.go" })

			// Start an Open of b.go whose Read blocks past Done.
			if err := ed1.Open("b.go", Lines{}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-st.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("premise: stuck Read on b.go never began")
			}

			if how == "Close" {
				if err := ed1.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
			} else {
				if err := ed1.Sleep(); err != nil {
					t.Fatalf("Sleep: %v", err)
				}
			}
			select {
			case <-ed1.Done():
			case <-time.After(10 * time.Second):
				t.Fatalf("ed1.Done never closed after %s", how)
			}

			// First editor's Done is closed; opening a second editor on the same
			// StateDir must not block the main thread for ed1's stuck drain.
			start := time.Now()
			ed2, err := newEditor(Options{
				Root:      "/ws",
				Store:     newMemStore(map[string]string{"/ws/a.go": sample, "/ws/b.go": sample}),
				StateDir:  dir,
				CloseWait: 50 * time.Millisecond,
			}, m.make)
			took := time.Since(start)
			if err != nil {
				t.Fatalf("second newEditor after %s+Done: %v", how, err)
			}
			t.Cleanup(func() {
				ed2.CloseDiscard()
				<-ed2.Done()
			})
			if took > loadbudget.Budget(200*time.Millisecond) {
				t.Fatalf("New after %s+Done took %v on the main thread (waited for stuck first editor's drain)", how, took)
			}
			if ed2.state == nil {
				t.Fatalf("New after %s+Done got no StateDir (ed2.state == nil while first editor's Done already closed)", how)
			}
		})
	}
}
