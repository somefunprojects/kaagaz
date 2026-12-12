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
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG (dropped-stale-load-poisons-session): When the first review load L1
// (rv.shown == nil, rv.sess == nil) finishes in a layout no longer chosen
// (!fits), poll() still installs w.rv.sess = res.sess before dropping L1.
// When the follow-up load L2 in the chosen layout then fails (res.err != nil),
// rv.sess is non-nil while rv.shown is nil. refreshReview, reviewNoteText,
// reviewTextIn and takeGitList all gate their no-document error reporting on
// rv.sess == nil && rv.err != "", so the error is swallowed: the pane stays
// stuck on "Loading review…", w.Message() never reports the failure, and
// ReviewText() / kgz review text return "The review document is being built…"
// with nil error.
func TestZZCallOrderReview2StaleFirstLoadErrorSwallowed(t *testing.T) {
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
	defer book.Close()

	hold := make(chan struct{})
	entered := make(chan struct{})
	var firstDone atomic.Bool
	var failAfter atomic.Bool
	w, err := New(Config{
		Root: server, Base: base, Book: book, Marks: reviewdoc.NewMemStore(),
		Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(ctx context.Context, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			if firstDone.CompareAndSwap(false, true) {
				close(entered)
				<-hold
			} else if failAfter.Load() {
				return nil, nil, errors.New("transient remote failure")
			}
			cs, err := changeset.Load(ctx, server, b, "", changeset.Options{Git: gitsource.Git})
			return cs, &wsfacts.Facts{}, err
		},
	}, "cmd/main.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	w.Run(s.h, CmdReviewPane)
	s.frame()
	<-entered

	// Before the initial default-order load L1 finishes, switch to call order
	// and inject a failure for the follow-up call-order load L2.
	failAfter.Store(true)
	w.Run(s.h, CmdOrderByCalls)
	close(hold)
	s.until("both loads settled", func() bool {
		return w.rv.loads >= 2 && !w.rv.loading && !w.reviewDirty.Load() && !w.Busy()
	})

	if w.rv.shown != nil {
		t.Fatalf("premise: stale initial load should not have been shown (shown=%v)", w.rv.shown)
	}
	if !strings.Contains(w.rv.err, "transient remote failure") {
		t.Fatalf("premise: expected load error recorded, got %q", w.rv.err)
	}

	note := w.reviewNoteText()
	if !strings.Contains(note, "transient remote failure") {
		t.Errorf("pane note swallowed failed follow-up load error: got %q (want error text, not stuck Loading)", note)
	}
	revText := w.ReviewText()
	if !strings.Contains(revText, "transient remote failure") {
		t.Errorf("ReviewText() swallowed failed follow-up load error: got %q", revText)
	}

	ctl := NewControl(w, wire.NewHub(nil))
	done := make(chan struct {
		info wire.ViewInfo
		err  error
	}, 1)
	go func() {
		info, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		done <- struct {
			info wire.ViewInfo
			err  error
		}{info, err}
	}()
	var res struct {
		info wire.ViewInfo
		err  error
	}
	s.until("kgz review text", func() bool {
		select {
		case res = <-done:
			return true
		default:
			return false
		}
	})
	if res.err == nil {
		t.Errorf("kgz review text returned nil error after failed follow-up load (text=%q)", res.info.Text)
	}
}

// BIG (dropped-stale-load-poisons-session): A stale load L1 built in a
// cancelled layout mutates w.rv.sess in place via ReloadLens before poll()
// drops it (!fits). When the follow-up load L2 in the chosen layout fails,
// the pane keeps the prior document shown (w.rv.shown, w.rv.load == L0) and
// settles idle, but w.rv.sess.Doc().Ledger remains L1 != w.rv.load.
// Consequently w.reading() permanently refuses every mark/unmark/bulk-tick
// on the kept document with "Review reloading — mark again after" even though
// no load is running or pending.
func TestZZCallOrderReview2StaleLoadFailedFollowupBlocksMarking(t *testing.T) {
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

	// Cancel back to Default before L1 lands, and fail the follow-up L2.
	failAfter.Store(true)
	w.Run(s.h, CmdOrderDefault)
	loadsBefore := w.rv.loads
	close(hCh)
	s.until("loads settled", func() bool {
		return w.rv.loads >= loadsBefore+2 && !w.rv.loading && !w.reviewDirty.Load() && !w.Busy()
	})

	if got := shownCodeDecls(w); !slices.Equal(got, rankOrder) {
		t.Fatalf("premise: kept document not in default order: got %q, want %q", got, rankOrder)
	}

	// Pick an unreviewed item of the kept document and tick it via markItem.
	target := w.rv.shown.Items[0]
	if target.State == reviewdoc.Reviewed {
		t.Fatal("premise: target item already reviewed")
	}
	w.markItem(target)
	s.frame()

	it, ok := w.rv.shown.Item(target.Content)
	if !ok || it.State != reviewdoc.Reviewed {
		t.Fatalf("marking item %q on kept shown document was refused after dropped stale load + failed follow-up (state=%v, msg=%q, sessLedger==load:%v, loading=%v, dirty=%v)",
			target.Header.Title, it.State, w.Message(), w.rv.sess.Doc().Ledger == w.rv.load, w.rv.loading, w.reviewDirty.Load())
	}
}

// SMALL (stale-torn-load-enters-adopt): poll() gates dropping a stale-layout
// load on `!fits && res.err == nil && !res.torn`, so a stale load that is also
// torn (!fits && res.torn) falls into the adoption branch instead of being
// dropped. Even though w.rv.load is guarded by `&& fits` so the stale document
// is not shown, the adoption branch still overwrites w.rv.baseID / w.resolvedBase
// and announces "Base moved to ..." from the unshown torn load.
func TestZZCallOrderReview2StaleTornLoadLeaksMovedBase(t *testing.T) {
	const (
		base1 = "1111111111111111111111111111111111111111"
		base2 = "2222222222222222222222222222222222222222"
	)
	dir := t.TempDir()
	server := filepath.Join(dir, "server")
	realBase, err := NewScratchWorkspace(server, layoutFiles(1))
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
	defer book.Close()

	var mu sync.Mutex
	var hold, entered chan struct{}
	var tornMoved, failAfter atomic.Bool
	w, err := New(Config{
		Root: server, Base: "", AutoBase: true, Book: book, Marks: reviewdoc.NewMemStore(),
		Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(ctx context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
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
			cs, err := changeset.Load(ctx, server, realBase, "", changeset.Options{Git: gitsource.Git})
			if err != nil {
				return nil, nil, err
			}
			if tornMoved.Load() {
				cs.Base.ID = base2
				cs.Base.Spec = "merge base with main"
				cs.Base.ByName = true
				cs.Base.Manifest = "moved-" + cs.Base.Manifest
				cs.Torn = true
			} else {
				cs.Base.ID = base1
				cs.Base.Spec = "merge base with main"
				cs.Base.ByName = true
			}
			return cs, &wsfacts.Facts{}, nil
		},
	}, "cmd/main.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	w.Run(s.h, CmdReviewPane)
	s.until("initial review", func() bool { return !w.Busy() && w.rv.shown != nil && len(w.rv.shown.Items) == 7 })
	if w.rv.baseID != base1 {
		t.Fatalf("premise: initial baseID = %q, want %q", w.rv.baseID, base1)
	}
	origScope := w.rv.shown.Scope

	// Start a call-order switch L1 that will come back torn with moved base2.
	mu.Lock()
	hold = make(chan struct{})
	entered = make(chan struct{})
	hCh, eCh := hold, entered
	mu.Unlock()
	tornMoved.Store(true)
	w.Run(s.h, CmdOrderByCalls)
	s.frame()
	<-eCh

	// Cancel back to default before L1 lands, and fail the follow-up L2.
	failAfter.Store(true)
	w.Run(s.h, CmdOrderDefault)
	loadsBefore := w.rv.loads
	close(hCh)
	s.until("loads settled", func() bool {
		return w.rv.loads >= loadsBefore+2 && !w.rv.loading && !w.reviewDirty.Load() && !w.rv.again && !w.Busy()
	})

	if w.rv.shown.Scope != origScope {
		t.Fatalf("premise: stale torn load should not have replaced w.rv.shown")
	}
	if w.rv.baseID != base1 {
		t.Fatalf("dropped stale torn load leaked baseID=%q (resolvedBase=%q) while w.rv.shown is still on base1=%q",
			w.rv.baseID, w.resolvedBase, base1)
	}
}
