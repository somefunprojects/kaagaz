package ui

import (
	"context"
	"errors"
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
)

func newRemoteLayoutWS(t *testing.T, load func(ctx context.Context, server, base string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error)) (*Workspace, *surface) {
	t.Helper()
	dir := t.TempDir()
	server := filepath.Join(dir, "server")
	base, err := NewScratchWorkspace(server, layoutFiles(1))
	if err != nil {
		t.Fatal(err)
	}
	for p, data := range layoutFiles(2) {
		if err := os.WriteFile(filepath.Join(server, filepath.FromSlash(p)), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	w, err := New(Config{
		Root: server, Base: base, Book: book, Marks: reviewdoc.NewMemStore(),
		Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(ctx context.Context, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return load(ctx, server, b, o)
		},
	}, "cmd/main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	inRank(w) // its users switch from the rank and back
	w.Event(s.h, port.FocusEvent{Focused: true})
	w.Run(s.h, CmdReviewPane)
	s.until("initial review", func() bool { return !w.Busy() && w.rv.shown != nil && len(w.rv.shown.Items) == 7 })
	return w, s
}

func shownCodeDecls(w *Workspace) []string {
	var out []string
	for _, it := range w.rv.shown.Items[:5] {
		out = append(out, strings.Join(it.Decls, "+"))
	}
	return out
}

// BIG (stale-load-layout): A stale load result racing a layout switch applies
// the cancelled layout to w.rv.shown instead of holding it back until a load
// matching w.rv.byCalls completes.
//
// Subtest 1 (followup_fails): starting in Default, user runs CmdOrderByCalls
// (L1 in flight), then cancels back with CmdOrderDefault before L1 finishes.
// When L1 finishes and follow-up L2 fails, poll() has already installed L1's
// cancelled Call Order document into w.rv.shown.
//
// Subtest 2 (tab_hidden_no_error): starting in Default, user runs
// CmdOrderByCalls (L1 in flight), then cancels back with CmdOrderDefault and
// closes the review tab before L1 finishes (zero injected errors). L1 still
// overwrites w.rv.shown with Call Order while L2 does not run, leaving
// w.rv.shown in Call Order even though w.rv.byCalls is false.
func TestZZCallOrderReviewStaleLoadAppliesCancelledLayout(t *testing.T) {
	t.Run("followup_fails", func(t *testing.T) {
		var mu sync.Mutex
		var hold, entered chan struct{}
		var failAfter atomic.Bool
		w, s := newRemoteLayoutWS(t, func(ctx context.Context, server, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			mu.Lock()
			h, e := hold, entered
			hold, entered = nil, nil
			mu.Unlock()
			if h != nil {
				close(e)
				<-h
			} else if failAfter.Load() {
				return nil, nil, errors.New("follow-up load failed")
			}
			cs, err := changeset.Load(ctx, server, b, "", changeset.Options{Git: gitsource.Git})
			return cs, &wsfacts.Facts{}, err
		})
		rankOrder := shownCodeDecls(w)
		if slices.Equal(rankOrder, layoutCode) {
			t.Fatal("premise: rank matches call layout")
		}

		mu.Lock()
		hold = make(chan struct{})
		entered = make(chan struct{})
		hCh, eCh := hold, entered
		mu.Unlock()
		w.Run(s.h, CmdOrderByCalls)
		s.frame()
		<-eCh

		failAfter.Store(true)
		w.Run(s.h, CmdOrderDefault)
		loadsBefore := w.rv.loads
		close(hCh)
		s.until("loads settled", func() bool { return w.rv.loads >= loadsBefore+2 && !w.rv.loading && !w.Busy() })

		if got := shownCodeDecls(w); !slices.Equal(got, rankOrder) {
			t.Fatalf("stale call-order load applied cancelled layout (byCalls=%v, sessCalls=%v):\ngot  %q\nwant %q",
				w.rv.byCalls, w.rv.sessCalls, got, rankOrder)
		}
	})

	t.Run("tab_hidden_no_error", func(t *testing.T) {
		var mu sync.Mutex
		var hold, entered chan struct{}
		w, s := newRemoteLayoutWS(t, func(ctx context.Context, server, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			mu.Lock()
			h, e := hold, entered
			hold, entered = nil, nil
			mu.Unlock()
			if h != nil {
				close(e)
				<-h
			}
			cs, err := changeset.Load(ctx, server, b, "", changeset.Options{Git: gitsource.Git})
			return cs, &wsfacts.Facts{}, err
		})
		rankOrder := shownCodeDecls(w)
		if slices.Equal(rankOrder, layoutCode) {
			t.Fatal("premise: rank matches call layout")
		}

		mu.Lock()
		hold = make(chan struct{})
		entered = make(chan struct{})
		hCh, eCh := hold, entered
		mu.Unlock()
		w.Run(s.h, CmdOrderByCalls)
		s.frame()
		<-eCh

		// Cancel back to Default and close the review tab before L1 lands.
		w.Run(s.h, CmdOrderDefault)
		w.Run(s.h, CmdTabClose)
		s.frame()
		if w.reviewShown() {
			t.Fatal("premise: review tab should be hidden")
		}
		loadsBefore := w.rv.loads
		close(hCh)
		s.until("stale load landed", func() bool { return w.rv.loads > loadsBefore && !w.rv.loading })

		if got := shownCodeDecls(w); !slices.Equal(got, rankOrder) {
			t.Fatalf("stale call-order load overwrote w.rv.shown while tab was hidden and byCalls=%v (sessCalls=%v):\ngot  %q\nwant %q",
				w.rv.byCalls, w.rv.sessCalls, got, rankOrder)
		}
	})
}

// BIG (layout-retry-noop): After a failed layout-switch load, retrying the same
// layout command (CmdOrderByCalls or CmdOrderDefault) is a silent no-op because
// setLayout only sets reviewDirty when w.rv.byCalls != byCalls. The pane stays
// stuck in the old layout while the status strip falsely announces the new one.
func TestZZCallOrderReviewFailedSwitchRetryNoOp(t *testing.T) {
	t.Run("retry_orderByCalls", func(t *testing.T) {
		var fail atomic.Bool
		w, s := newRemoteLayoutWS(t, func(ctx context.Context, server, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			if fail.Load() {
				return nil, nil, errors.New("transient remote failure")
			}
			cs, err := changeset.Load(ctx, server, b, "", changeset.Options{Git: gitsource.Git})
			return cs, &wsfacts.Facts{}, err
		})

		// Transient failure during switch to call order.
		fail.Store(true)
		loads := w.rv.loads
		w.Run(s.h, CmdOrderByCalls)
		s.until("failed switch", func() bool { return w.rv.loads > loads && !w.Busy() })

		// Transient error clears; user runs CmdOrderByCalls again.
		fail.Store(false)
		loads2 := w.rv.loads
		w.Run(s.h, CmdOrderByCalls)
		s.frame()
		s.frame()
		if w.rv.loads == loads2 && !w.rv.loading && !w.reviewDirty.Load() {
			t.Fatalf("retrying CmdOrderByCalls after a failed switch load triggered no reload (loads=%d, byCalls=%v, sessCalls=%v, msg=%q, shown=%q)",
				w.rv.loads, w.rv.byCalls, w.rv.sessCalls, w.Message(), shownCodeDecls(w))
		}
	})

	t.Run("retry_orderDefault", func(t *testing.T) {
		var fail atomic.Bool
		w, s := newRemoteLayoutWS(t, func(ctx context.Context, server, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			if fail.Load() {
				return nil, nil, errors.New("transient remote failure")
			}
			cs, err := changeset.Load(ctx, server, b, "", changeset.Options{Git: gitsource.Git})
			return cs, &wsfacts.Facts{}, err
		})

		// First switch cleanly into call order.
		loads := w.rv.loads
		w.Run(s.h, CmdOrderByCalls)
		s.until("calls layout", func() bool { return w.rv.loads > loads && !w.Busy() })
		if !slices.Equal(shownCodeDecls(w), layoutCode) {
			t.Fatalf("premise: not in call layout: %q", shownCodeDecls(w))
		}

		// Transient failure during switch back to default order.
		fail.Store(true)
		loads2 := w.rv.loads
		w.Run(s.h, CmdOrderDefault)
		s.until("failed default switch", func() bool { return w.rv.loads > loads2 && !w.Busy() })

		// Transient error clears; user runs CmdOrderDefault again.
		fail.Store(false)
		loads3 := w.rv.loads
		w.Run(s.h, CmdOrderDefault)
		s.frame()
		s.frame()
		if w.rv.loads == loads3 && !w.rv.loading && !w.reviewDirty.Load() {
			t.Fatalf("retrying CmdOrderDefault after a failed switch load triggered no reload (loads=%d, byCalls=%v, sessCalls=%v, msg=%q, shown=%q)",
				w.rv.loads, w.rv.byCalls, w.rv.sessCalls, w.Message(), shownCodeDecls(w))
		}
	})
}
