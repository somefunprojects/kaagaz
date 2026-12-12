package ui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// BIG (Open question b): openTourBehind adds a Results tab via w.addTab without
// calling w.settle(). When ShowTour starts while a file is open (first == "")
// and the user closes the last file and Review to the empty state before the
// tour lands, openTourBehind appends the tour tab alongside w.emptyTab on
// paneLeft without settling. paneLeft.cur stays w.emptyTab while paneTabs() has
// length 1 (no strip), leaving the tour tab hidden and unreachable behind the
// empty state.
func TestZZPt2OpenTourBehindOnEmptyStateSettlesEmptyTab(t *testing.T) {
	for _, onePaneMode := range []bool{false, true} {
		name := "two-pane"
		if onePaneMode {
			name = "one-pane"
		}
		t.Run(name, func(t *testing.T) {
			x := newControlled(t)
			refsFiles(t, x)
			w, s := x.l.W, x.s
			if onePaneMode {
				w.cfg.Layout = LayoutFile
			}
			s.settle()

			// Start ShowTour while a file is open (first == "").
			req := tourOf(t, x, "# T\n\nIntro.\n\nStop.\npkg/d.go:2-3\n")
			type res struct {
				info wire.ViewInfo
				err  error
			}
			done := make(chan res, 1)
			go func() {
				info, err := x.c.Show(context.Background(), req)
				done <- res{info, err}
			}()

			// Wait without pumping frames so ShowTour queues c.do after Place().
			deadline := time.Now().Add(5 * time.Second)
			for {
				w.mu.Lock()
				n := len(w.pending)
				w.mu.Unlock()
				if n > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("setup: ShowTour did not place its opening")
				}
				time.Sleep(time.Millisecond)
			}

			// Close every open tab (last file and Review) before the tour lands.
			for range 4 {
				w.Run(s.h, CmdTabClose)
			}
			if w.HasFile() || w.reviewTab() != nil || !w.onEmpty() {
				t.Fatalf("setup: expected empty state, hasFile=%v rev=%v onEmpty=%v", w.HasFile(), w.reviewTab() != nil, w.onEmpty())
			}

			// Pump frames so the late tour lands on the empty state via openTourBehind.
			var got res
			s.until("tour Show returned", func() bool {
				s.frame()
				select {
				case got = <-done:
					return true
				default:
					return false
				}
			})
			if got.err != nil {
				t.Fatalf("tour Show failed: %v", got.err)
			}
			s.frame()
			if !got.info.Background {
				t.Fatalf("setup: expected late tour (Background=true), got info=%+v", got.info)
			}

			if slices.Contains(w.sides[paneLeft].tabs, w.emptyTab) && len(w.sides[paneLeft].tabs) > 1 {
				t.Fatalf("BIG: openTourBehind skipped settle() and left emptyTab in paneLeft.tabs alongside tour (onePane=%v tabs=%d strip=%+v curIsEmpty=%v)",
					w.lay.onePane, len(w.sides[paneLeft].tabs), w.lay.strips[paneLeft].tabSpecs, w.sides[paneLeft].cur == w.emptyTab)
			}
			if w.onEmpty() {
				t.Fatalf("BIG: tour landed behind emptyTab with no strip (paneTabs=%d onEmpty=%v)",
					len(w.paneTabs()), w.onEmpty())
			}
		})
	}
}

// SMALL: Review reload (CmdReviewReload / ctrl-alt-L) while the empty pane is
// focused in two-pane mode with Review visible beside it is silently dropped by
// emptyCmd.
func TestZZPt2ReviewReloadFromEmptyPaneTwoPane(t *testing.T) {
	w, s := emptySurface(t, nil)
	s.settle()
	if w.lay.onePane || !w.reviewShown() || !w.onEmpty() {
		t.Fatalf("setup: onePane=%v reviewShown=%v onEmpty=%v", w.lay.onePane, w.reviewShown(), w.onEmpty())
	}

	before := w.rv.loads
	ran := w.Run(s.h, CmdReviewReload)
	s.settle()

	if !ran && w.rv.loads == before && !strings.Contains(w.Message(), "Reload") {
		t.Fatalf("SMALL: CmdReviewReload from empty pane with visible Review was dropped (ran=%v loads=%d->%d msg=%q)",
			ran, before, w.rv.loads, w.Message())
	}
}
