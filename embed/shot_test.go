package embed

// WritePNG with a view that draws no frame of its own, as a view in a host
// window off the screen (giosurface's hidden-window rig found Gio draws
// none there): every frame is a Snapshot's. The picture's pixels are
// giosurface's business (its snapshot tests); here, what the editor
// showed in the frame the picture was taken from.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// shotSurface is a hidden view: no frame unless Snapshot draws one, under
// the view's lock, by giosurface.View.Snapshot's rule: the picture is from
// a frame after which settled says true and nothing asked for a frame
// while it ran (a wake, an Invalidate).
type shotSurface struct {
	woke   atomic.Int64
	c      port.Client
	mu     sync.Mutex // the view's lock
	done   chan struct{}
	once   sync.Once
	frames atomic.Int64
	// shown is the file pane's text in the frame of the last picture, and
	// focus the workspace's focus then ("results": a tour).
	shown, focus string
	tries        atomic.Int64
	unsettled    atomic.Int64
	fail         error // Snapshot's answer, if set
}

// shotHost: an Invalidate is a frame asked for.
type shotHost struct{ s *shotSurface }

func (h shotHost) Invalidate()            { h.s.woke.Add(1) }
func (h shotHost) InvalidateAt(time.Time) {}
func (h shotHost) WriteClipboard(string)  {}
func (h shotHost) RequestPaste()          {}
func (h shotHost) SetCursor(port.Cursor)  {}
func (h shotHost) RequestFocus()          {}
func (h shotHost) OffscreenFrame() bool   { return true } // as giosurface's snapHost

func (s *shotSurface) SetFrame(x, y, w, h float32) {}
func (s *shotSurface) SetHidden(bool)              {}
func (s *shotSurface) SetScale(float32)            {}
func (s *shotSurface) Focus()                      {}
func (s *shotSurface) Restore()                    {}
func (s *shotSurface) Blur()                       {}
func (s *shotSurface) Focused() bool               { return false }
func (s *shotSurface) Close()                      { s.once.Do(func() { close(s.done) }) }
func (s *shotSurface) Done() <-chan struct{}       { return s.done }
func (s *shotSurface) Err() error                  { return nil }

func (s *shotSurface) Snapshot(ctx context.Context, settled func() bool) (*image.RGBA, error) {
	if s.fail != nil {
		return nil, s.fail
	}
	for {
		s.tries.Add(1)
		s.mu.Lock()
		woke := s.woke.Load()
		s.c.Frame(shotHost{s}, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, &testCanvas{}, testShaper{W: 8})
		s.frames.Add(1)
		ok := settled() && s.woke.Load() == woke
		if !ok {
			s.unsettled.Add(1)
		}
		if ok {
			if cl, isCl := s.c.(*client); isCl {
				if ws := cl.ws.Load(); ws != nil {
					s.shown, s.focus = ws.Text(), ws.Focus()
				}
			}
		}
		s.mu.Unlock()
		if ok {
			return image.NewRGBA(image.Rect(0, 0, 4, 3)), nil
		}
		select {
		case <-ctx.Done():
			return nil, giosurface.ErrSnapshotUnsettled
		case <-s.done:
			return nil, giosurface.ErrSnapshotClosed
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func newShotRig(t *testing.T) (*Editor, *shotSurface, *host) {
	t.Helper()
	h := &host{t: t}
	o := Options{Root: localRoot(t), Deliver: h.deliver, OnEvent: h.onEvent}
	var sf *shotSurface
	ed, err := newEditor(o, func(c port.Client, _ surfaceOptions) (surface, error) {
		sf = &shotSurface{c: c, done: make(chan struct{})}
		if wk, ok := c.(port.Wakeable); ok {
			wk.SetWake(func() { sf.woke.Add(1) })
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
		r95Close(ed)
		select {
		case <-ed.Done():
		case <-time.After(20 * time.Second):
			t.Error("Close did not finish")
		}
	})
	return ed, sf, h
}

func shot(t *testing.T, ed *Editor) error {
	t.Helper()
	var b bytes.Buffer
	err := ed.WritePNG(&b)
	if err == nil {
		if _, derr := png.Decode(&b); derr != nil {
			t.Fatalf("not a PNG: %v", derr)
		}
	} else if b.Len() > 0 {
		t.Errorf("%d bytes written beside the error %v", b.Len(), err)
	}
	return err
}

// The promise: a change asked just before (no frame in between, none
// ever) is in the picture: an Open, another Open, back, forward.
func TestWritePNGShowsTheChangeJustAsked(t *testing.T) {
	ed, sf, _ := newShotRig(t)
	steps := []struct {
		what string
		do   func() error
		want string
	}{
		{"Open a.go", func() error { return ed.Open("a.go", Lines{From: 3, To: 3}) }, "func One()"},
		{"Open b.go", func() error { return ed.Open("b.go", Lines{}) }, "var B = 2"},
		{"back", func() error { return ed.Run(ui.CmdNavBack) }, "func One()"},
		{"forward", func() error { return ed.Run(ui.CmdNavForward) }, "var B = 2"},
		{"Reveal a.go", func() error { return ed.Reveal("a.go", Lines{From: 7, To: 7}) }, "func One()"},
	}
	for _, st := range steps {
		if err := st.do(); err != nil {
			t.Fatalf("%s: %v", st.what, err)
		}
		if err := shot(t, ed); err != nil {
			t.Fatalf("%s, then WritePNG: %v", st.what, err)
		}
		if !strings.Contains(sf.shown, st.want) {
			t.Fatalf("%s: the picture's frame shows %q, want %q in it (an older state)", st.what, sf.shown, st.want)
		}
	}
	if n := sf.frames.Load(); n == 0 {
		t.Fatal("rig: no frame")
	}
	t.Logf("%d pictures from %d frames (%d not settled)", len(steps), sf.frames.Load(), sf.unsettled.Load())
}

// Something the host asked still under way at the bound: ErrNotSettled,
// no picture, and it returns at the bound.
func TestWritePNGNotSettled(t *testing.T) {
	was := shotWait
	shotWait = 200 * time.Millisecond
	defer func() { shotWait = was }()
	ed, sf, _ := newShotRig(t)
	ed.shotHold.Add(1) // an Open resolving that never ends
	t0 := time.Now()
	err := shot(t, ed)
	ed.shotHold.Add(-1)
	if !errors.Is(err, ErrNotSettled) {
		t.Fatalf("%v, want not settled", err)
	}
	if d := time.Since(t0); d > 3*time.Second {
		t.Errorf("returned after %v", d)
	}
	if sf.tries.Load() < 2 {
		t.Errorf("tried %d times: it should look again until the bound", sf.tries.Load())
	}
}

// Not attached; a view that cannot picture; closed; asleep: an error at
// once, never a wait or a picture.
func TestWritePNGRefusals(t *testing.T) {
	h := &host{t: t}
	ed, err := newEditor(Options{Root: localRoot(t), Deliver: h.deliver, OnEvent: h.onEvent}, (&fakeMaker{}).make)
	if err != nil {
		t.Fatal(err)
	}
	if err := shot(t, ed); !errors.Is(err, ErrNoPicture) {
		t.Errorf("not attached: %v, want ErrNoPicture", err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := shot(t, ed); !errors.Is(err, ErrNoPicture) {
		t.Errorf("a view with no Snapshot: %v, want ErrNoPicture", err)
	}
	closeOK(t, ed)
	if err := shot(t, ed); !errors.Is(err, ErrClosed) {
		t.Errorf("closed: %v, want ErrClosed", err)
	}

	sl, _, _ := newShotRig(t)
	if err := sl.Sleep(); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	if err := shot(t, sl); !errors.Is(err, ErrClosed) {
		t.Errorf("asleep: %v, want ErrClosed", err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Errorf("took %v", d)
	}
}

// Close while WritePNG waits for the editor to settle: it returns then,
// with ErrClosed, not at its bound.
func TestWritePNGCloseDuringWait(t *testing.T) {
	ed, _, _ := newShotRig(t)
	ed.shotHold.Add(1)
	defer ed.shotHold.Add(-1)
	errc := make(chan error, 1)
	go func() { errc <- shot(t, ed) }()
	time.Sleep(50 * time.Millisecond)
	t0 := time.Now()
	ed.CloseDiscard()
	select {
	case err := <-errc:
		if !errors.Is(err, ErrClosed) {
			t.Errorf("%v, want ErrClosed", err)
		}
		if d := time.Since(t0); d > 2*time.Second {
			t.Errorf("returned %v after Close", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("WritePNG outlived Close")
	}
}

// An agent's tour (kgz show over Serve) while the view is hidden: the
// request waits for a frame, and none comes but WritePNG's. The pictures
// taken while it waits answer it; once the agent has its answer, the
// picture shows the tour.
func TestWritePNGShowsAnAgentsTourWhileHidden(t *testing.T) {
	ed, sf, _ := newShotRig(t)
	l := inproc.Listen("shot-tour")
	if err := ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-shot"}); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	if err := shot(t, ed); err != nil {
		t.Fatal(err)
	}
	cl, err := dial(t, l, "ws-shot", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	req := wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: []wire.TourPart{
		{Lines: []string{"Words."}},
		{Text: "Here.", Stop: &wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 3}}},
	}}
	shown := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := cl.Show(ctx, req)
		shown <- err
	}()
	var answered bool
	for end := time.Now().Add(15 * time.Second); !answered && time.Now().Before(end); {
		select {
		case err := <-shown:
			if err != nil {
				t.Fatalf("kgz show: %v", err)
			}
			answered = true
		default:
			if err := shot(t, ed); err != nil && !errors.Is(err, ErrNotSettled) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !answered {
		t.Fatal("the agent's tour was never answered")
	}
	if err := shot(t, ed); err != nil {
		t.Fatal(err)
	}
	if sf.focus != "results" {
		t.Fatalf("the picture after the tour's answer shows focus %q (text %q), want the tour", sf.focus, sf.shown)
	}
}

// On the host's UI thread (the macOS main thread, the view's goroutine, a
// synchronous host callback), as Show: ErrUIThread at once, whether or not
// the pane is on screen; the view is never asked. Off it: the view's
// answer (this fake has no Snapshot: ErrNoPicture).
func TestWritePNGRefusesUIThread(t *testing.T) {
	var ed *Editor
	var keyErr error
	r := newRig(t, Options{
		Root: localRoot(t),
		HostKey: func(KeyPress) bool {
			keyErr = shot(t, ed)
			return false
		},
	})
	ed = r.ed
	r.open("a.go", Lines{})
	r.settle()

	var uiErr error
	done := make(chan struct{})
	go func() {
		r.sf.on(func(port.Client, port.Host) { uiErr = shot(t, ed) })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("WritePNG hung on the view's goroutine")
	}
	if !errors.Is(uiErr, ErrUIThread) {
		t.Fatalf("on the view's goroutine: %v, want ErrUIThread", uiErr)
	}

	var mainErr error
	mainDone := make(chan struct{})
	go func() {
		r.sf.mainG.Store(uint64(goid()))
		defer r.sf.mainG.Store(0)
		mainErr = shot(t, ed)
		close(mainDone)
	}()
	select {
	case <-mainDone:
	case <-time.After(3 * time.Second):
		t.Fatal("WritePNG hung on the host's main thread")
	}
	if !errors.Is(mainErr, ErrUIThread) {
		t.Fatalf("on the host's main thread: %v, want ErrUIThread", mainErr)
	}

	_ = r.sf.opts.HostKey(KeyPress{Chars: "a"})
	if !errors.Is(keyErr, ErrUIThread) {
		t.Fatalf("inside HostKey: %v, want ErrUIThread", keyErr)
	}
	if err := shot(t, ed); !errors.Is(err, ErrNoPicture) {
		t.Fatalf("off the UI thread: %v, want the view's ErrNoPicture", err)
	}
}

// The view's main thread did not answer whether it is on screen: the host
// gets ErrNotSettled, and its text says why.
func TestWritePNGMainThreadDidNotAnswer(t *testing.T) {
	ed, sf, _ := newShotRig(t)
	sf.fail = fmt.Errorf("%w: the main thread did not answer whether the view is on screen", giosurface.ErrSnapshotUnsettled)
	err := shot(t, ed)
	if !errors.Is(err, ErrNotSettled) || !strings.Contains(err.Error(), "main thread did not answer") {
		t.Fatalf("%v, want ErrNotSettled saying the main thread did not answer", err)
	}
}

// A job posted to the workspace and not yet run (its wake still on its
// way): not settled.
func TestWritePNGNotSettledWhileWorkQueued(t *testing.T) {
	ed, _, _ := newShotRig(t)
	if err := shot(t, ed); err != nil {
		t.Fatal(err)
	}
	ws := ed.cl.ws.Load()
	if ws == nil || !ed.settledForShot() {
		t.Fatal("rig: not settled to begin with")
	}
	ws.Post(func(port.Host) {}, nil)
	if ed.settledForShot() {
		t.Fatal("settled with a posted job not yet run")
	}
}

// A frame drawn for a picture runs on the caller's goroutine: that
// goroutine does not become the view's UI goroutine, so the same host
// worker may picture the pane again (and call Show) afterwards.
func TestWritePNGTwiceFromOneWorker(t *testing.T) {
	ed, _, _ := newShotRig(t)
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := shot(t, ed); err != nil {
			t.Fatalf("picture %d from the same goroutine: %v", i, err)
		}
	}
	if ed.onUIThread() {
		t.Fatal("the worker that took pictures is taken for the UI thread")
	}
}
