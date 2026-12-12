// Promise 3 (and 5): When Close's work could not finish by Done, Err names
// exactly what was not kept and names nothing that was kept; panics inside
// Close's work must not silently drop StateDir writes or leak the StateDir hold.
package embed

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// TestZZNeonDoneErrFalselyNamesDraftKeptBeforeDone checks Promise 3: when
// CloseWait is short (1 ns, or 20 ms with a 150 ms Frame) and Close's work
// finishes cleanly well before Done's bound (CloseWait + 2 s), keeping the
// comment being typed in StateDir's journal before Done closes, Err() after
// Done must not falsely report ErrDraftNotKept.
func TestZZNeonDoneErrFalselyNamesDraftKeptBeforeDone(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cw         time.Duration
		frameDelay time.Duration
	}{
		{"CloseWait_20ms_frame_150ms", 20 * time.Millisecond, 150 * time.Millisecond},
		{"CloseWait_1ns_frame_50ms", time.Nanosecond, 50 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, dir := stateRoot(t)
			r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: tc.cw})
			r.open("a.go", Lines{From: 2, To: 2})
			r.settle()

			r.sf.spec("ctrl-alt-C")
			r.typeOK("kept before done")
			waitFor(t, "comment box has unsaved typing", func() bool {
				var typing bool
				r.sf.on(func(port.Client, port.Host) {
					if ws := r.ed.cl.ws.Load(); ws != nil {
						_, typing = ws.UnsavedNow()
					}
				})
				return typing
			})

			// Hold a Frame briefly (past CloseWait, well before CloseWait + 2 s) so
			// Close's waiter hits CloseWait before ws.Close() runs keepComposed().
			bc := &neonBlockingCanvas{entered: make(chan struct{}), release: make(chan struct{})}
			go func() {
				select {
				case r.sf.in <- func() {
					r.sf.c.Frame(&fakeHost{}, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, bc, testShaper{W: 8})
				}:
				case <-r.sf.done:
				}
			}()
			select {
			case <-bc.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("premise: Frame never entered")
			}
			time.AfterFunc(tc.frameDelay, func() { close(bc.release) })

			closeOK(t, r.ed)
			select {
			case <-r.ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("Done never closed")
			}

			// Verify the typed comment WAS durably kept in StateDir's journal.
			realRoot, err := comments.Canonical(root)
			if err != nil {
				t.Fatal(err)
			}
			bk, err := comments.OpenWorkspace(realRoot, comments.PerUser{Dir: filepath.Join(r.ed.state.dir, "comments")}, comments.Options{})
			if err != nil {
				t.Fatalf("reopening journal after Done: %v", err)
			}
			defer bk.Close()
			if got := len(bk.Draft()); got != 1 {
				t.Fatalf("premise: expected 1 kept draft in journal after Done, got %d", got)
			}

			if err := r.ed.Err(); err != nil {
				t.Fatalf("comment WAS kept in StateDir before Done, yet Err() = %v (want nil)", err)
			}
		})
	}
}
