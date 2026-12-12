package fyneembed

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// TestWakeInFyneDoAfterSleepIsQuick: the owner's swap of editors on one
// StateDir (at every base move), as a Fyne host does it: on Fyne's
// goroutine (fyne.DoAndWait), Sleep the pane and make the next one on the
// same Options right away. The old editor's view is a real one
// (giosurface) whose teardown needs the main thread's queue, which nothing
// runs while the host is in New (here nothing runs it at all: the test
// process has no main loop, as the host's main thread is busy). New must
// not wait for that teardown: it goes ahead once the old editor's own
// writes are done and its hold on StateDir is let go (R105 (A)'s rule).
// The test driver gives the window no native handle, so the editor is
// attached by hand to one the process never services.
func TestWakeInFyneDoAfterSleepIsQuick(t *testing.T) {
	loadbudget.Watch(t)
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eo := embed.Options{Root: root, StateDir: filepath.Join(t.TempDir(), "state")}
	p, err := New(win, eo, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Editor().Attach(0xdead0000); err != nil {
		t.Fatalf("Attach to a parent nobody services: %v", err)
	}
	if err := p.Editor().Open("a.go", embed.Lines{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the open's read lands (the view never draws: no frame needed)

	var took time.Duration
	var next *Pane
	var sleepErr, newErr error
	fyne.DoAndWait(func() {
		if sleepErr = p.Sleep(); sleepErr != nil {
			return
		}
		start := time.Now()
		next, newErr = New(win, eo, Options{})
		took = time.Since(start)
	})
	if sleepErr != nil {
		t.Fatalf("Sleep: %v", sleepErr)
	}
	if newErr != nil {
		t.Fatalf("New after Sleep on the same StateDir: %v", newErr)
	}
	defer func() { // both editors' work over before the test's folders go
		next.CloseDiscard()
		for _, ed := range []*embed.Editor{next.Editor(), p.Editor()} {
			select {
			case <-ed.Done():
			case <-time.After(10 * time.Second):
				t.Error("an editor's Close did not finish")
			}
		}
	}()
	if took > loadbudget.Budget(200*time.Millisecond) {
		t.Errorf("New inside fyne.Do after Sleep held Fyne's goroutine %v: it waited for StateDir behind the old view's teardown", took)
	}
}
