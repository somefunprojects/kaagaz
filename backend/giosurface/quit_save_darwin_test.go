//go:build darwin && !ios

package giosurface

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gioui.org/app"
)

const quitBehindFrameDir = "DT_TEST_QUIT_BEHIND_FRAME_DIR"

// R73.1 on Quit's route (SIGTERM): the frame in hand is slower than
// quitWait, and cmd-S waits behind it. Quit's own exit must not overtake
// them: when the frame ends the main thread takes the key, then the quit,
// and the process ends with the text saved. A process of its own; the
// child plays the main thread, with no window and no application.
func TestQuitDoesNotOvertakeASaveBehindASlowFrame(t *testing.T) {
	if dir := os.Getenv(quitBehindFrameDir); dir != "" {
		quitBehindFrame(dir)
		return
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestQuitDoesNotOvertakeASaveBehindASlowFrame$")
	cmd.Env = append(os.Environ(), quitBehindFrameDir+"="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the child: %v\n%s", err, out)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "f.txt")); err != nil || string(got) != "new old\n" {
		t.Errorf("at the process's end the file holds %q (%v): Quit overtook the save the person asked for", got, err)
	}
}

func quitBehindFrame(dir string) {
	q, err := newQuitSave(dir)
	if err != nil {
		os.Exit(4)
	}
	mainCloser.Store(q.close)
	observeTerminate()

	entered, idle := make(chan struct{}), make(chan struct{})
	var once sync.Once
	q.s.platBlurred = true
	q.s.onFocus = func() { // the event in hand
		once.Do(func() {
			close(entered)
			time.Sleep(quitWait + time.Second)
		})
	}
	go func() {
		defer close(idle)
		q.s.handle(app.ConfigEvent{Config: app.Config{Focused: true}})
	}()
	<-entered
	if !Quit() {
		os.Exit(5)
	}
	<-idle // the main thread is back at its run loop: the key, then the quit
	q.typeSaveType()
	postWillTerminate()
	os.Exit(3)
}
