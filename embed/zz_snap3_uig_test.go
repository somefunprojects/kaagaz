package embed

// Review round 3 (writepng-fresh-snapshot), open question 1: a frame of
// Snapshot's own runs on WritePNG's caller's goroutine. embed's client no
// longer takes that goroutine for the view's (OffscreenFrame), but the
// workspace keeps a UI goroutine of its own: ui.Workspace.Frame's first
// line (noteFrame) records the goroutine of every Frame, the picture's
// included. While the pane is hidden no real frame comes to put it back,
// so the host's worker that took the picture is the workspace's "UI
// goroutine" from then on: the same worker's next Show of a file reaches
// Opening.Load, which refuses it (ui.ErrOnUIGoroutine), and the host is
// told the file "could not be opened".

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZSnap3ShowAfterWritePNGOnTheSameWorker(t *testing.T) {
	ed, _, _ := newShotRig(t)
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	// The host's worker (this goroutine) takes a picture of the hidden pane:
	// the frame is drawn here.
	if err := shot(t, ed); err != nil {
		t.Fatal(err)
	}

	// The same worker then asks to show another file. The hidden view draws
	// no frame of its own, so the Show's answer waits for one: another
	// worker takes pictures (each one a frame) once the Show had time to
	// read its file, as TestWritePNGShowsAnAgentsTourWhileHidden does.
	stop := make(chan struct{})
	pumped := make(chan struct{})
	go func() {
		defer close(pumped)
		select {
		case <-stop:
			return
		case <-time.After(500 * time.Millisecond):
		}
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = ed.WritePNG(discard{})
			time.Sleep(10 * time.Millisecond)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := ed.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go"}})
	close(stop)
	<-pumped
	if err != nil {
		if strings.Contains(err.Error(), "UI goroutine") {
			t.Fatalf("Show of b.go on the worker that just called WritePNG: %v\n"+
				"(the picture's own frame left the workspace taking this worker for its UI goroutine: ui.Workspace.Frame's noteFrame)", err)
		}
		t.Fatalf("Show of b.go after WritePNG on the same worker: %v", err)
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
