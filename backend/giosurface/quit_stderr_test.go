//go:build unix

package giosurface

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/app"

	"github.com/somefunprojects/kaagaz/internal/display"
)

const quitStuckHandlerEnv = "DT_TEST_STUCK_HANDLER" // route|dir

// The event in hand is in the middle of a log line nobody reads when the
// quit comes. Waiting for that event is waiting on stderr: the quit lets go
// of the line, and so the cmd-S behind it is still taken and saved.
func TestAQuitDoesNotWaitForAnEventThatIsLogging(t *testing.T) {
	if dir := os.Getenv(quitStuckHandlerEnv); dir != "" {
		q, err := newQuitSave(dir)
		if err != nil {
			os.Exit(4)
		}
		entered := make(chan struct{})
		q.s.platBlurred = true
		q.s.onFocus = func() {
			select {
			case <-entered:
			default:
				close(entered)
				display.Logf("ui: internal error in event")
			}
		}
		mainCloser.Store(q.close)
		q.typeSaveType()
		go q.s.handle(app.ConfigEvent{Config: app.Config{Focused: true}})
		<-entered
		time.Sleep(100 * time.Millisecond)
		willTerminate()
		os.Exit(0)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	revcoreFill(t, w)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), terminateWait-time.Second/2)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAQuitDoesNotWaitForAnEventThatIsLogging$")
	cmd.Env = append(os.Environ(), quitStuckHandlerEnv+"="+dir)
	cmd.Stderr = w
	if err := cmd.Run(); err != nil {
		t.Errorf("the quit waited for an event that waits on stderr: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "f.txt")); err != nil || string(got) != "new old\n" {
		t.Errorf("the file holds %q (%v): the cmd-S behind that event was lost", got, err)
	}
}
