package embed

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// The empty state (ui/empty.go) on Wake and on first attach: a workspace
// with tabs to put back never shows it, at any frame boundary from the
// attach on; one with none shows it once it is ready.
func TestEmptyStateNeverOnWakeWithTabs(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.settle()
	if err := r.ed.Sleep(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Sleep did not finish")
	}
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	seen, has := 0, false
	for end := time.Now().Add(10 * time.Second); !has; {
		if time.Now().After(end) {
			t.Fatal("a.go never came back")
		}
		r2.onWS(func(ws *ui.Workspace, _ port.Host) {
			if ws.EmptyShown() {
				seen++
			}
			has = ws.HasFile()
		})
	}
	if seen > 0 {
		t.Fatalf("the empty state showed at %d frame boundaries before the session's tab", seen)
	}
	if r2.reopened().Tabs[0].Path != "a.go" {
		t.Fatal("woke to another tab")
	}

	// a first attach with nothing to put back: the empty state, once ready
	r3 := newRig(t, Options{Root: localRoot(t)})
	shown := false
	for end := time.Now().Add(10 * time.Second); !shown; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the empty state never showed with no file")
		}
		r3.onWS(func(ws *ui.Workspace, _ port.Host) { shown = ws.EmptyShown() })
	}
}
