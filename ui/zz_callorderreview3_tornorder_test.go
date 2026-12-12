package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG (relayout-adopts-torn-order): fitLayout's completion callback replaces
// w.rv.order and calls w.orderAgain() whenever co.doc.Ledger == rv.load,
// without checking whether that load is torn. poll() intentionally leaves
// w.rv.order and agentWalk alone on a torn load (ui/review.go:798,
// callorder.go:16-17), while still advancing rv.load so the torn document can
// be shown while it retries. When a layout switch happens while a torn load
// is in flight, fitLayout runs on the torn document and overwrites w.rv.order
// with the torn load's call order:
//   - Any item transiently absent in the torn read is dropped from order.keys,
//     so when the clean retry restores it, alt-F6's order is permanently
//     reordered compared to the same torn load without a layout switch.
//   - An active agent order is rebuilt against the torn load, falsely
//     dropping stops and announcing them "no longer on changed lines".
func TestZZCallOrderReview3TornLoadRelayoutCorruptsCallOrder(t *testing.T) {
	baseFiles := map[string]string{
		"a/a.go": "package a\n\nfunc Alpha() int { return 1 }\n",
		"b/b.go": "package b\n\nfunc Beta() int { return 1 }\n",
	}
	targetFiles := map[string]string{
		"a/a.go": "package a\n\nfunc Alpha() int { return 2 }\n",
		"b/b.go": "package b\n\nfunc Beta() int { return 2 }\n",
	}

	run := func(t *testing.T, switchLayout bool) (keysBefore, keysAfter []string, sawDropped bool) {
		t.Helper()
		dir := t.TempDir()
		server := filepath.Join(dir, "server")
		base, err := NewScratchWorkspace(server, baseFiles)
		if err != nil {
			t.Fatal(err)
		}
		for p, data := range targetFiles {
			if err := os.WriteFile(filepath.Join(server, filepath.FromSlash(p)), []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer book.Close()

		var mu sync.Mutex
		var hold, entered chan struct{}
		var nextTorn atomic.Bool
		var tornSawOnce atomic.Bool

		w, err := New(Config{
			Root: server, Base: base, Book: book, Marks: reviewdoc.NewMemStore(),
			Port: fake.New(), Font: testFont(), Strict: true,
			ReviewLoad: func(ctx context.Context, b string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				mu.Lock()
				h, e := hold, entered
				hold, entered = nil, nil
				mu.Unlock()
				if h != nil {
					close(e)
					<-h
				}
				cs, err := changeset.Load(ctx, server, b, "", changeset.Options{Git: gitsource.Git})
				if err != nil {
					return nil, nil, err
				}
				if nextTorn.Swap(false) {
					// Simulate a torn read where a/a.go was transiently not
					// seen as changed while an agent was mid-write.
					cs.Torn = true
					cs.Files = slices.DeleteFunc(slices.Clone(cs.Files), func(f *changeset.FileChange) bool {
						return f.NewPath == "a/a.go" || f.OldPath == "a/a.go"
					})
					tornSawOnce.Store(true)
				}
				return cs, &wsfacts.Facts{}, nil
			},
		}, "a/a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()

		s := newSurface(t, w)
		inRank(w) // the switch below is from the rank: a review opens in call order
		w.Event(s.h, port.FocusEvent{Focused: true})
		w.Run(s.h, CmdReviewPane)
		s.until("initial review", func() bool {
			return !w.Busy() && w.rv.shown != nil && w.rv.order != nil && len(w.rv.order.keys) == 2
		})

		// Set an agent order covering a/a.go:3 so we also catch a spurious
		// rebuild of agentWalk against the torn load.
		ctl := NewControl(w, wire.NewHub(nil))
		done := make(chan error, 1)
		go func() {
			_, err := ctl.Show(context.Background(), wire.ShowRequest{
				Kind: wire.ShowReviewOrder,
				Tour: []wire.TourPart{{Stop: &wire.Ref{Path: "a/a.go", Lines: &wire.LineRange{From: 3, To: 3}}}},
			})
			done <- err
		}()
		s.until("set agent order", func() bool {
			select {
			case err = <-done:
				return true
			default:
				return false
			}
		})
		if err != nil {
			t.Fatalf("set agent order: %v", err)
		}
		if w.rv.agentWalk == nil || w.rv.agentWalk.dropped != 0 {
			t.Fatalf("premise: expected 0 dropped stops, got %+v", w.rv.agentWalk)
		}

		keysBefore = slices.Clone(w.rv.order.keys)
		if w.rv.sessCalls {
			t.Fatal("premise: the review is in call order before the switch")
		}

		// Trigger a reload that comes back torn (missing a/a.go), then its
		// automatic retry comes back clean with both a/a.go and b/b.go.
		mu.Lock()
		hold = make(chan struct{})
		entered = make(chan struct{})
		hCh, eCh := hold, entered
		mu.Unlock()
		nextTorn.Store(true)

		loadsBefore := w.rv.loads
		w.Run(s.h, CmdReviewReload)
		s.frame()
		<-eCh
		if switchLayout {
			w.Run(s.h, CmdOrderByCalls)
		}
		close(hCh)

		// Drive frames until both the torn load and its clean retry settle,
		// watching whether agentWalk ever drops the stop during the transition.
		s.until("torn load and clean retry settled", func() bool {
			if w.rv.agentWalk != nil && w.rv.agentWalk.dropped > 0 {
				sawDropped = true
			}
			if strings.Contains(w.Message(), "no longer on changed lines") {
				sawDropped = true
			}
			return tornSawOnce.Load() && w.rv.loads >= loadsBefore+2 &&
				!w.rv.loading && !w.rv.relaying && !w.rv.again && !w.reviewDirty.Load() && !w.Busy() &&
				w.rv.shown != nil && !w.rv.shown.Progress().Torn &&
				w.rv.order != nil && w.rv.order.doc == w.rv.shown &&
				(w.rv.agentWalk != nil && w.rv.agentWalk.co == w.rv.order)
		})

		if switchLayout {
			relaidOut(t, w, nil) // the switch relaid out, after the torn load
		} else if w.rv.sessCalls {
			t.Fatal("premise: in call order with no switch")
		}
		keysAfter = slices.Clone(w.rv.order.keys)
		return keysBefore, keysAfter, sawDropped
	}

	// Control: without a layout switch, the torn load leaves callOrder alone,
	// so the clean retry preserves the exact alt-F6 key order and never drops
	// the agent order stop.
	noSwitchBefore, noSwitchAfter, noSwitchDropped := run(t, false)
	if !slices.Equal(noSwitchBefore, noSwitchAfter) {
		t.Fatalf("premise: without layout switch, torn load changed callOrder keys from %q to %q", noSwitchBefore, noSwitchAfter)
	}
	if noSwitchDropped {
		t.Fatalf("premise: without layout switch, torn load dropped agent order stop")
	}

	// With a layout switch during the torn load, fitLayout must not adopt the
	// torn load's call order or rebuild agentWalk against it.
	switchBefore, switchAfter, switchDropped := run(t, true)
	if !slices.Equal(switchBefore, switchAfter) {
		t.Fatalf("layout switch during torn load permanently reordered alt-F6 callOrder keys:\nbefore: %q\nafter:  %q",
			switchBefore, switchAfter)
	}
	if switchDropped {
		t.Fatalf("layout switch during torn load rebuilt agentWalk against torn doc and falsely dropped agent order stop")
	}
}
