package ui

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// BIG (Promise 3): When Review is on paneLeft BEFORE the last file (e.g.
// paneLeft = [Review, a.go]), closing a.go appends the new placeholder after
// a.go before dropTab, so neighbour() picks the placeholder (empty state)
// instead of the open Review tab.
func TestZZPtCloseLastFileWithReviewBeforeItOnSameSideShowsReview(t *testing.T) {
	w, s := onePaneTabs(t, "a.go", "b.go")
	// Move Review onto paneLeft, then open b.go and close a.go so paneLeft is [Review, b.go].
	w.Run(s.h, CmdReviewPane)
	s.settle()
	w.Run(s.h, CmdTabToFirst)
	s.settle()
	s.open("b.go")
	if err := w.CloseFile(s.h, "a.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got := sideTitles(w, paneLeft); got != "Review b.go" {
		t.Fatalf("setup: expected paneLeft [Review b.go], got %q", got)
	}

	// Close the last file b.go -> Review is open and must be shown, not the empty state.
	w.Run(s.h, CmdTabClose)
	s.settle()
	if !w.reviewShown() || w.onPlaceholder() {
		t.Fatalf("BIG: closing last file with Review open before it on paneLeft showed placeholder (reviewShown=%v onPlaceholder=%v focus=%q)",
			w.reviewShown(), w.onPlaceholder(), w.Focus())
	}
}

// BIG (R113): The empty-state placeholder must never appear as a tab in any
// strip. After closing the last file (with Review on paneRight) and running
// cmd-shift-F from Review, Results is added to paneLeft alongside w.noFile;
// in a two-pane layout layTabs renders w.noFile as a dead tab in paneLeft's strip.
func TestZZPtPlaceholderNeverAppearsInTwoPaneStrip(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta")

	// Close the last file -> Review on paneRight is focused, paneLeft holds w.noFile.
	s.key("cmd-W")
	s.settle()
	if w.HasFile() || !w.reviewShown() {
		t.Fatalf("setup: hasFile=%v reviewShown=%v", w.HasFile(), w.reviewShown())
	}

	// Search from Review -> Results opens on paneLeft alongside w.noFile.
	s.searchFor("beta")
	s.frame()

	if w.lay.onePane {
		t.Skip("setup expected two-pane layout")
	}
	if slices.Contains(w.lay.strips[paneLeft].tabsOf, w.noFile) {
		t.Fatalf("BIG: empty-state placeholder exposed in two-pane tab strip: %+v", w.lay.strips[paneLeft].tabSpecs)
	}
}

type ptBlockingReadStore struct {
	filestore.Store
	blockName string
	entered   chan struct{}
	release   chan struct{}
}

func (b *ptBlockingReadStore) Read(ctx context.Context, path string) ([]byte, filestore.Identity, error) {
	if filepath.Base(path) == b.blockName {
		select {
		case b.entered <- struct{}{}:
		default:
		}
		select {
		case <-b.release:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return b.Store.Read(ctx, path)
}

// BIG (Promise 3): Closing the last file while another open is in flight
// restores w.noFile while Review is open and focused. Because w.noFile was never
// painted and w.pending/w.flights is non-empty, emptyUp() returns false, so
// frame.go blanks the entire window (hiding Review) and emptyTakes drops all input.
func TestZZPtCloseLastFileDuringSlowOpenDoesNotBlankReview(t *testing.T) {
	w, s := onePaneTabs(t, "a.go", "slow.go")
	bs := &ptBlockingReadStore{
		Store:     w.cfg.Store,
		blockName: "slow.go",
		entered:   make(chan struct{}, 1),
		release:   make(chan struct{}),
	}
	defer close(bs.release)
	w.cfg.Store = bs
	s.settle()

	// Start a slow async open of slow.go.
	o := w.Place()
	if err := o.For("slow.go"); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer o.End()
		if err := o.Load(context.Background()); err == nil {
			w.post(func(h port.Host) { _ = o.Show(h, nil) })
		}
	}()
	<-bs.entered

	// Close the last open file a.go while slow.go is still reading -> Review should show and stay responsive.
	w.Run(s.h, CmdTabClose)
	s.frame()
	if w.HasFile() || !w.reviewShown() {
		t.Fatalf("setup: hasFile=%v reviewShown=%v", w.HasFile(), w.reviewShown())
	}

	s.frame()
	rp := w.whereIs(w.reviewTab())
	if !visible(w.lay.body[rp]) || w.lay.tab[rp] != w.reviewTab() {
		t.Fatalf("BIG: Review pane blanked during in-flight open after closing last file (emptyUp=%v body=%v tab=%v)",
			w.emptyUp(), w.lay.body[rp], w.lay.tab[rp])
	}
}

// BIG (Promise 3): Reopening a closed last file via CmdTabReopen while a
// Results tab still holds its document (was == true) hits nav.go's direct
// w.addTab branch before showIn, bypassing openTabIn/dropNoFile. The reopened
// file is shown on screen while w.noFile remains live in paneLeft and
// w.HasFile() stays false (so typing via TextInput is dropped forever).
func TestZZPtReopenHeldLastFileClearsPlaceholder(t *testing.T) {
	w, s := onePaneTabs(t, "a.go", "b.go")
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()

	// Focus a.go and close it (its document remains held by Results).
	s.pressStrip("a.go", false)
	w.Run(s.h, CmdTabClose)
	s.settle()
	if w.HasFile() || w.noFile == nil {
		t.Fatalf("setup: expected no file after closing last file (hasFile=%v noFile=%v)", w.HasFile(), w.noFile != nil)
	}

	// Reopen a.go with CmdTabReopen from the Results tab.
	w.Run(s.h, CmdTabReopen)
	s.settle()
	if w.cur.path != "a.go" {
		t.Fatalf("setup: a.go did not reopen (cur=%q msg=%q)", w.cur.path, w.Message())
	}
	if !w.HasFile() || w.noFile != nil {
		t.Fatalf("BIG: reopened held last file left stale placeholder alive (HasFile=%v noFile=%v paneLeft=%q)",
			w.HasFile(), w.noFile != nil, sideTitles(w, paneLeft))
	}
}
