package embed

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// WritePNG's errors. None is ever an older picture.
var (
	// ErrNoPicture: the editor has nothing to draw into yet: not attached,
	// its view not made, no size or scale known (never shown, and no
	// SetFrame with a size), too large, or the view on screen drew no
	// frame in time (WritePNG never draws ahead of a view on screen).
	ErrNoPicture = errors.New("embed: the editor's view cannot be pictured yet")
	// ErrNotSettled: the editor was still changing (a file being opened or
	// read, a review being built, frames still asked for) when WritePNG
	// gave up waiting: no picture was taken.
	ErrNotSettled = errors.New("embed: the editor was still changing: no picture taken")
)

// shotWait is how long WritePNG waits for the editor to settle.
var shotWait = 5 * time.Second

// snapshotter is the view's picture (giosurface.View.Snapshot).
type snapshotter interface {
	Snapshot(ctx context.Context, settled func() bool) (*image.RGBA, error)
}

// WritePNG writes a picture of the editor as it is now to w, as PNG: what
// its view shows, whether or not the view (or the host's window) is on the
// screen. On screen it is the view's next real frame (never one drawn
// ahead of the screen); off screen, where the view draws no frames, a
// frame WritePNG draws (giosurface.View.Snapshot). A change asked before
// the call (Open, Reveal, Run, an agent's request already answered) is in
// the picture: WritePNG waits, up to a few seconds, until no such change
// is under way (a file being opened or read, a review being built) and
// returns ErrNotSettled if one still is. It never returns an older
// picture. Call it off the host's UI thread, as Show: on it (the macOS
// main thread, the view's goroutine, a synchronous host callback) it
// returns ErrUIThread at once, the pane on screen or not.
//
// The picture is in device pixels at the scale the view last drew with
// (before it ever drew: SetScale's, else the window's), the size of the
// view's frame. It is the editor alone: no pointer, no input method
// window, nothing the host draws over the view, no native dialog, opaque
// white where the editor paints nothing; the caret and hover are as the
// editor holds them. See README.md.
func (e *Editor) WritePNG(w io.Writer) (err error) {
	defer safego.Catch("embed: Editor.WritePNG", e.caught(&err))
	defer diskguard.UI("Editor.WritePNG")() // the host's UI thread: no file system call (R102)
	if e.onUIThread() {
		return ErrUIThread // it waits for the view's frame, which needs that thread (as Show)
	}
	if err := e.refuse(); err != nil {
		return err
	}
	e.mu.Lock()
	sf := e.sf
	e.mu.Unlock()
	sn, ok := sf.(snapshotter)
	if !ok { // nil: not attached
		return fmt.Errorf("%w: not attached", ErrNoPicture)
	}
	ctx, cancel := context.WithTimeout(e.ctx, shotWait)
	defer cancel()
	img, err := sn.Snapshot(ctx, e.settledForShot)
	switch {
	case err == nil:
	case e.isClosed() || errors.Is(err, giosurface.ErrSnapshotClosed):
		if serr := e.stopped(); serr != nil {
			return serr
		}
		return ErrClosed
	case errors.Is(err, giosurface.ErrSnapshotMainThread):
		return ErrUIThread // the view's frame needs the thread this call holds
	case err == giosurface.ErrSnapshotUnsettled:
		return ErrNotSettled
	case errors.Is(err, giosurface.ErrSnapshotUnsettled): // why, when it says more (the main thread did not answer)
		return fmt.Errorf("%w: %v", ErrNotSettled, err)
	case errors.Is(err, giosurface.ErrSnapshotNoView), errors.Is(err, giosurface.ErrSnapshotNoSize), errors.Is(err, giosurface.ErrSnapshotTooBig), errors.Is(err, giosurface.ErrSnapshotNoFrame):
		return fmt.Errorf("%w: %v", ErrNoPicture, err)
	default:
		if serr := e.stopped(); serr != nil {
			return serr // the frame panicked: the editor stopped (R100)
		}
		return fmt.Errorf("%w: %v", ErrNoPicture, err)
	}
	if err := png.Encode(w, img); err != nil {
		return fmt.Errorf("embed: writing the picture: %w", err) // the writer's error
	}
	return nil
}

// settledForShot: nothing the host asked is still on its way to the
// screen. Called by the view's Snapshot after a frame, on the view's lock,
// where the workspace may be read as on its own goroutine.
func (e *Editor) settledForShot() bool {
	if e.shotHold.Load() > 0 || e.reopening.Load() {
		return false
	}
	ws := e.cl.ws.Load()
	if ws == nil {
		return false // New's load is under way
	}
	return !ws.Busy() && !ws.Queued()
}
