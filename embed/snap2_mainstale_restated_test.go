package embed

// Review round 2 of WritePNG (t3/writepng-fresh-snapshot, a9ef23623 and
// 85f2664cb). On macOS the host's UI thread is the main thread; with the
// pane on screen, giosurface's Snapshot there (shownOnMain) never waits:
// it pictures the view's last paint when "nothing is due since", which it
// reads as: the surface's asked flag is false (no wake since the paint)
// and settled() is true.
//
// But the editor's wake does not reach the surface on the caller's
// goroutine: client.wakeUp hands it to a goroutine of its own
// (safego.Go, so a wake on the main thread cannot deadlock in Gio). And
// settledForShot does not count a job posted to the workspace and not yet
// run (ws.Busy has no look at w.posted / w.jobs; Run takes no shotHold).
// So between the host's Run (back, forward, any command) returning and
// that wake goroutine getting a CPU, a WritePNG on the same thread sees
// asked false and settled true, and returns the paint from before the
// change: a silently old picture, which the promise forbids ("never an
// older one; if it cannot, an error").
//
// The surface here is giosurface's on-screen, main-thread rule, line for
// line (snapshot.go shownOnMain; gio.go paint swaps asked at a real frame;
// surface.wakeUp sets asked). The wake goroutine is held back by the test
// to make the scheduling gap certain; on a loaded machine the same gap is
// a matter of when the goroutine runs.

// Restated by the manager (Claude Opus 5.5, 2026-12-05) from the reviewer's
// TestZZSnap2MainThreadPictureAfterRunIsNeverTheOldPaint (zz_snap2_mainstale_test.go,
// skipped by name in zz_skips_test.go). Round 3's fallback refuses WritePNG on the UI
// thread with ErrUIThread (as Show); the rig's goroutine runs the view's frames, so it is
// the UI thread and the refusal is the fix. The original accepted only ErrNotSettled.
// Same promise: never the paint from before the change; a refusal is kept.

import (
	"context"
	"errors"
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// rs2MainSurface: a view on screen whose Snapshot is called on the main
// thread (giosurface shownOnMain). Real frames are the test's.
type rs2MainSurface struct {
	c       port.Client
	mu      sync.Mutex // the view's lock (clientMu)
	done    chan struct{}
	once    sync.Once
	asked   atomic.Bool // surface.asked: set by every wake, swapped at a real paint
	painted int
	paint   string // the file pane's text in the last real paint (what the screen shows)
	picture string // the text in the paint the last picture was of

	hold    atomic.Bool
	release chan struct{}
}

func (s *rs2MainSurface) SetFrame(x, y, w, h float32) {}
func (s *rs2MainSurface) SetHidden(bool)              {}
func (s *rs2MainSurface) SetScale(float32)            {}
func (s *rs2MainSurface) Focus()                      {}
func (s *rs2MainSurface) Restore()                    {}
func (s *rs2MainSurface) Blur()                       {}
func (s *rs2MainSurface) Focused() bool               { return false }
func (s *rs2MainSurface) Close()                      { s.once.Do(func() { close(s.done) }) }
func (s *rs2MainSurface) Done() <-chan struct{}       { return s.done }
func (s *rs2MainSurface) Err() error                  { return nil }

type rs2Host struct{ s *rs2MainSurface }

func (h rs2Host) Invalidate()            { h.s.asked.Store(true) }
func (h rs2Host) InvalidateAt(time.Time) {}
func (h rs2Host) WriteClipboard(string)  {}
func (h rs2Host) RequestPaste()          {}
func (h rs2Host) SetCursor(port.Cursor)  {}
func (h rs2Host) RequestFocus()          {}

// realFrame is the view's own frame on screen (gio.go paint: asked is
// swapped before the client paints).
func (s *rs2MainSurface) realFrame() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked.Store(false)
	s.c.Frame(rs2Host{s}, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, &testCanvas{}, testShaper{W: 8})
	s.painted++
	if cl, ok := s.c.(*client); ok {
		if ws := cl.ws.Load(); ws != nil {
			s.paint = ws.Text()
		}
	}
}

// Snapshot is shownOnMain: the last paint if nothing is due since, else
// ErrSnapshotUnsettled at once.
func (s *rs2MainSurface) Snapshot(ctx context.Context, settled func() bool) (*image.RGBA, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.painted == 0 || s.asked.Load() || settled != nil && !settled() {
		return nil, giosurface.ErrSnapshotUnsettled
	}
	s.picture = s.paint
	return image.NewRGBA(image.Rect(0, 0, 4, 3)), nil
}

func TestSnap2RestatedMainThreadPictureAfterRunIsNeverTheOldPaint(t *testing.T) {
	h := &host{t: t}
	o := Options{Root: localRoot(t), Deliver: h.deliver, OnEvent: h.onEvent}
	sf := &rs2MainSurface{done: make(chan struct{}), release: make(chan struct{})}
	ed, err := newEditor(o, func(c port.Client, _ surfaceOptions) (surface, error) {
		sf.c = c
		if wk, ok := c.(port.Wakeable); ok {
			wk.SetWake(func() { // surface.wakeUp, as the client's wake goroutine calls it
				if sf.hold.Load() {
					<-sf.release // that goroutine not run yet
				}
				sf.asked.Store(true)
			})
		}
		return sf, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	h.ed.Store(ed)
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sf.hold.Store(false)
		select {
		case <-sf.release:
		default:
			close(sf.release)
		}
		r95Close(ed)
		select {
		case <-ed.Done():
		case <-time.After(20 * time.Second):
			t.Error("Close did not finish")
		}
	})

	// frames until the screen shows the state and nothing is due
	settle := func(what string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
			sf.realFrame()
			time.Sleep(5 * time.Millisecond)
			if !sf.asked.Load() && ed.settledForShot() {
				return
			}
		}
		t.Fatalf("rig: %s never settled", what)
	}
	if err := ed.Open("a.go", Lines{From: 3, To: 3}); err != nil {
		t.Fatal(err)
	}
	settle("Open a.go")
	if err := ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	settle("Open b.go")
	if !strings.Contains(sf.paint, "var B = 2") {
		t.Fatalf("rig: the screen shows %q, want b.go", sf.paint)
	}

	// The host, on its UI thread: back, then a picture at once.
	sf.hold.Store(true)
	if err := ed.Run(ui.CmdNavBack); err != nil {
		t.Fatal(err)
	}
	err = shot(t, ed)
	switch {
	case errors.Is(err, ErrNotSettled), errors.Is(err, ErrUIThread):
		return // refused: kept (round 3: WritePNG on the UI thread is ErrUIThread)
	case err != nil:
		t.Fatalf("WritePNG after back: %v", err)
	}
	if !strings.Contains(sf.picture, "func One()") {
		t.Fatalf("on the main thread with the pane on screen, WritePNG right after Run(back) gave a picture of the paint before the change (b.go shown: %v), not an error: the editor's wake reaches the view on a goroutine of its own, and settledForShot does not count the posted job, so shownOnMain took \"nothing due since\"", strings.Contains(sf.picture, "var B = 2"))
	}
}
