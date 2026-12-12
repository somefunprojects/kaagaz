package ui

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

type rev3WakeHost struct {
	testHost
	wake func()
	mu   sync.Mutex
	ats  []*time.Timer
}

func (h *rev3WakeHost) Invalidate() { h.wake() }
func (h *rev3WakeHost) InvalidateAt(at time.Time) {
	d := time.Until(at)
	if d <= 0 {
		h.wake()
		return
	}
	t := time.AfterFunc(d, h.wake)
	h.mu.Lock()
	h.ats = append(h.ats, t)
	h.mu.Unlock()
}
func (h *rev3WakeHost) stop() {
	h.mu.Lock()
	for _, t := range h.ats {
		t.Stop()
	}
	h.ats = nil
	h.mu.Unlock()
}

// SERIOUS: On a wake-driven workspace (frames run only when SetWake or
// Host.Invalidate asks for one, as in the real window and embed), a CheckDisk
// report that arrives while a host look is in flight loses its wake forever:
// lookForUnaccounted schedules time.AfterFunc using the OLD rv.hostNext
// (already in the past), which fires while rv.looking is still true. When the
// host look finishes, takeTreeLook sets rv.hostNext = now + hostGap(rv.hostN)
// (1s..8s ahead) without arming a wake timer for the new rv.hostNext. poll
// skips starting the second look because now < rv.hostNext, leaving rv.hostAsk
// true with no timer ever armed. After hostGap elapses, no frame runs and the
// review still says "1 reviewed · 0 open" (both pane shown and pane hidden).
func TestZZRev3F2iReportDuringHostLookLostWake(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		name := "shown"
		if hidden {
			name = "hidden"
		}
		t.Run(name, func(t *testing.T) {
			r := unaccOpen(t, map[string]string{})
			w := r.l.W
			if hidden {
				w.cfg.Layout = LayoutFile
				w.Run(r.s.h, CmdFilePane)
				r.s.settle()
				if w.reviewShown() {
					t.Fatal("premise: review pane must be hidden")
				}
			}

			woke := make(chan struct{}, 1)
			signalWake := func() {
				select {
				case woke <- struct{}{}:
				default:
				}
			}
			wh := &rev3WakeHost{wake: signalWake}
			t.Cleanup(wh.stop)
			w.SetWake(signalWake)

			runFrame := func() {
				w.Frame(wh, port.FrameInfo{Now: time.Now(), Size: r.s.size, Scale: 2}, &testCanvas{}, testShaper{W: 8})
			}
			// Unfocus the editor (the user is in the agent's terminal, where the
			// agent writes files; no cursor-blink InvalidateAt runs while unfocused).
			w.Event(wh, port.FocusEvent{Focused: false})
			runFrame()
			wh.stop()

			look1Started := make(chan struct{}, 4)
			look1Release := make(chan struct{})
			var calls atomic.Int32
			prev := reviewMoved
			reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
				if calls.Add(1) == 1 {
					look1Started <- struct{}{}
					select {
					case <-look1Release:
					case <-ctx.Done():
						return "", ctx.Err()
					}
					return "", nil
				}
				return cs.Moved(ctx)
			}
			t.Cleanup(func() { reviewMoved = prev })

			// Drain any pending wakes before starting.
			for len(woke) > 0 {
				<-woke
			}

			// 1. Trigger host look #1 with an unchanged tracked path.
			uiMBWrite(t, r.root, "n.txt", "one\n")
			w.CheckDisk(filepath.Join(r.root, "n.txt"))

			// Pump ONLY on wakes until look #1 starts.
			deadline := time.After(3 * time.Second)
		waitLook1:
			for {
				select {
				case <-look1Started:
					break waitLook1
				case <-woke:
					runFrame()
				case <-deadline:
					t.Fatal("premise: host look #1 never started")
				}
			}

			// 2. While host look #1 is in flight (after git read the tree),
			// write a brand-new file and report it via CheckDisk.
			uiMBWrite(t, r.root, "brandnew.txt", "by the agent\n")
			w.CheckDisk(filepath.Join(r.root, "brandnew.txt"))

			// Drain the immediate wake fired while look #1 is still running.
			drainUntil := time.After(150 * time.Millisecond)
		drainEarly:
			for {
				select {
				case <-woke:
					runFrame()
				case <-drainUntil:
					break drainEarly
				}
			}

			// 3. Finish host look #1 (saw no change; takeTreeLook bumps hostNext to now + 1s).
			close(look1Release)

			// 4. Drive frames STRICTLY on wakes for 2.5 s (well past hostGap(1) = 1 s).
			end := time.After(2500 * time.Millisecond)
		waitAfter:
			for {
				select {
				case <-woke:
					runFrame()
				case <-end:
					break waitAfter
				}
			}

			cov := r.cov()
			txt := w.ReviewText()
			if !strings.Contains(cov, "changed since loaded") || !strings.Contains(txt, "changed since") {
				t.Fatalf("pane %s: report during host look #1 lost its wake after hostNext: calls=%d, hostAsk=%v, Busy=%v, cov=%q",
					name, calls.Load(), w.rv.hostAsk, w.Busy(), cov)
			}
		})
	}
}
