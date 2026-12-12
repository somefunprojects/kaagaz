package embed

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// slowStatStore wraps memStore and pauses Stat/Read on a named file until
// released, so tests can order reopen vs host Open deterministically.
type slowStatStore struct {
	*memStore
	mu      sync.Mutex
	holdFor string
	entered chan struct{}
	release chan struct{}
}

func (s *slowStatStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	s.mu.Lock()
	hold := s.holdFor != "" && strings.HasSuffix(name, "/"+s.holdFor)
	entered, release := s.entered, s.release
	if hold {
		s.holdFor = "" // once
	}
	s.mu.Unlock()
	if hold {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return filestore.Identity{}, ctx.Err()
		}
	}
	return s.memStore.Stat(ctx, name)
}

// When a StateDir has a.go saved at line 40, and the host opens a.go at line 1
// (where line 1 is empty) before reopen finishes, the host's Open(a.go, 1..1)
// must win over the saved caret position.
func TestNeonHostOpenEmptyLine1BeatsStateDirReopen(t *testing.T) {
	var b strings.Builder
	b.WriteString("\n") // line 1 is empty
	for i := 2; i <= 60; i++ {
		fmt.Fprintf(&b, "line %d content\n", i)
	}
	st := &slowStatStore{
		memStore: newMemStore(map[string]string{
			"/mem/ws/a.go": b.String(),
			"/mem/ws/b.go": "package b\n",
		}),
	}
	stateDir := t.TempDir()

	// Session 1: open a.go at line 40 and b.go, then close to save session.json.
	r1 := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: stateDir})
	r1.open("b.go", Lines{From: 1, To: 1})
	r1.open("a.go", Lines{From: 40, To: 40})
	r1.state("a.go at 40", func(s State) bool { return s.Path == "a.go" && s.Selection.From == 40 })
	closeOK(t, r1.ed)
	<-r1.ed.Done()

	// Session 2: hold reopen's Stat of b.go so host Open(a.go, 1..1) lands first.
	st.mu.Lock()
	st.holdFor = "b.go"
	st.entered = make(chan struct{})
	st.release = make(chan struct{})
	st.mu.Unlock()

	r2 := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: stateDir})
	<-st.entered // reopen is now paused before putting tabs back

	r2.open("a.go", Lines{From: 1, To: 1})
	r2.state("host opened a.go at line 1", func(s State) bool { return s.Path == "a.go" && s.Selection.From == 1 })

	// Let reopen finish.
	close(st.release)
	waitFor(t, "reopen finished", func() bool {
		r2.ed.state.mu.Lock()
		defer r2.ed.state.mu.Unlock()
		return len(r2.ed.state.unput) == 0 && r2.ed.state.sidesPut
	})

	// Flush a frame so any PutBack is observed.
	var sel Lines
	r2.sf.on(func(port.Client, port.Host) {
		sel = r2.ed.State().Selection
	})
	if sel.From != 1 {
		t.Fatalf("StateDir reopen overwrote host Open(a.go, 1..1) with line %d", sel.From)
	}
}
