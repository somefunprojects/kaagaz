package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/port"
)

// Review findings (rev-daily-goto-symbol) for Cut 1: Go to symbol (file + workspace).

// BIG: When the Keys tab is open in the file side (w.cur is still the file
// behind it, w.fileSide() is still that side), CmdSymbolWorkspace is allowed
// (ui/keystab.go). Jumping to a workspace symbol in w.cur hits `if t == w.cur`
// in jumpSymbolWS and only calls w.setFocus(h, paneLeft), leaving the Keys tab
// visible on screen instead of showing the target file (R88).
func TestZZRevSymbolWorkspaceJumpFromKeysTabShowsTargetFile(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		return WorkspaceSymbols{
			Symbols: []WorkspaceSymbol{
				{Name: "Last", Kind: "func", Path: "a.go", Line: 18, Col: 6},
			},
			Total: 1,
		}, nil
	})
	s.caretTo(0)

	// Open Keys tab over the file side; a.go remains w.cur behind it.
	w.Run(s.h, CmdKeysList)
	s.frame()
	if w.Focus() != "keys" {
		t.Fatalf("expected focus on keys, got %q", w.Focus())
	}

	// Open workspace symbol picker from Keys tab and jump to a.go:Last.
	w.Run(s.h, CmdSymbolWorkspace)
	s.until("ws symbols loaded", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 1
	})
	s.press(port.KeyEnter, 0)
	s.settle()

	if w.inp != nil {
		t.Fatalf("expected input slot closed after jump, got %+v", w.inp)
	}
	if w.Focus() != "file" {
		t.Fatalf("expected Keys tab replaced by target file (focus=\"file\"), got focus=%q", w.Focus())
	}
	if got := s.caretLine(); got != 17 {
		t.Fatalf("caret line = %d, want 17 (func Last)", got)
	}
}

// BIG: When focus is on the Review pane (paneRight) and the user jumps to a
// workspace symbol in w.cur (a.go on paneLeft), jumpSymbolWS switches focus
// to paneLeft before calling w.jumpTo without calling w.leave() first. As a
// result, nav.back records a.go (or nothing if caret was already at off), so
// CmdNavBack cannot return to the Review pane.
func TestZZRevSymbolWorkspaceJumpFromReviewRecordsReviewInNavBack(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		return WorkspaceSymbols{
			Symbols: []WorkspaceSymbol{
				{Name: "Last", Kind: "func", Path: "a.go", Line: 18, Col: 6},
			},
			Total: 1,
		}, nil
	})
	// Caret already starts on line 17 in a.go; focus moves to Review.
	s.caretTo(17)
	w.Run(s.h, CmdReviewPane)
	s.frame()
	if w.Focus() != "review" {
		t.Fatalf("expected focus on review, got %q", w.Focus())
	}

	w.Run(s.h, CmdSymbolWorkspace)
	s.until("ws symbols loaded", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 1
	})
	s.press(port.KeyEnter, 0)
	s.settle()

	if w.Focus() != "file" || s.caretLine() != 17 {
		t.Fatalf("expected jump to a.go:17, got focus=%q line=%d", w.Focus(), s.caretLine())
	}

	// CmdNavBack must return to Review, where the jump originated.
	w.Run(s.h, CmdNavBack)
	s.frame()
	if w.Focus() != "review" {
		t.Fatalf("after CmdNavBack: focus = %q, want \"review\"", w.Focus())
	}
}

// BIG: When a workspace symbol points to a file deleted from disk since the
// index snapshot, Local.Read succeeds with OnDisk()==false and land() installs
// the tab in w.tabs/w.names without adding a strip tab (w.fileTab==nil).
// jumpSymbolWS calls w.closeTab(h, t.path), which returns "not open in a tab"
// and leaks the stale !OnDisk() tab in w.tabs forever — blocking subsequent
// jumps even after the file is recreated on disk.
func TestZZRevSymbolWorkspaceDeletedFileDoesNotLeakStaleTab(t *testing.T) {
	w, m, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\nfunc Alpha() {}\n",
		"b.go": "package b\n\nfunc Beta() {}\n",
	}, "a.go", nil)
	s.c.keep = true
	s.settle()

	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		return WorkspaceSymbols{
			Symbols: []WorkspaceSymbol{
				{Name: "Beta", Kind: "func", Path: "b.go", Line: 3, Col: 6},
			},
			Total: 1,
		}, nil
	})

	// Delete b.go from disk before jumping.
	bKey := memRoot + "/b.go"
	m.mu.Lock()
	delete(m.files, bKey)
	m.mu.Unlock()

	w.Run(s.h, CmdSymbolWorkspace)
	s.until("ws symbols loaded", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 1
	})
	s.press(port.KeyEnter, 0)
	s.settle()

	if !strings.Contains(w.Message(), "no longer exists on disk") {
		t.Fatalf("expected missing-disk refusal, got %q", w.Message())
	}
	if _, leaked := w.tabs["b.go"]; leaked {
		t.Fatalf("stale !OnDisk tab leaked in w.tabs for deleted b.go")
	}

	// Recreate b.go on disk and jump again: must open and jump to Beta.
	m.mu.Lock()
	m.files[bKey] = []byte("package b\n\nfunc Beta() {}\n")
	m.n++
	m.ver[bKey] = m.n
	m.mu.Unlock()

	w.Run(s.h, CmdSymbolWorkspace)
	s.until("ws symbols reloaded", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 1
	})
	s.press(port.KeyEnter, 0)
	s.until("recreated b.go opened", func() bool {
		s.frame()
		return w.Summary().File == "b.go"
	})
	if got := s.caretLine(); got != 2 {
		t.Fatalf("caret line = %d, want 2 (func Beta)", got)
	}
}

// BIG: When a large Go file is background-parsing (ready==false on open) and
// the parse completes before the next frame, pressing Enter passes idx=0
// (from sf.sel==0 while reading) to jumpSymbolFile. jumpSymbolFile syncs
// sf.rows and sets sf.sel=at (the caret's declaration), then checks
// `if idx >= len(sf.rows)` — which is false — and silently jumps to row 0
// (the first declaration in the file) instead of refusing or using sf.sel.
func TestZZRevSymbolFileEnterWhenBackgroundParseJustFinishedDoesNotJumpToZero(t *testing.T) {
	was := godecl.SyncBytes
	godecl.SyncBytes = 0 // force async outline parsing
	t.Cleanup(func() { godecl.SyncBytes = was })

	w, _, s := newOutline(t, outlineGo)
	s.settle()

	// Place caret inside func Last (line 18, declaration index 4).
	s.caretTo(18)
	// Edit line 18 so this revision is not yet parsed in godecl.Memo.
	s.typeText(" ")

	woken := make(chan struct{}, 16)
	w.SetWake(func() {
		select {
		case woken <- struct{}{}:
		default:
		}
	})

	if !w.Run(s.h, CmdSymbolFile) {
		t.Fatalf("CmdSymbolFile refused: %q", w.Message())
	}
	if w.inp == nil || w.inp.symFile == nil || !w.inp.symFile.reading {
		t.Fatalf("expected inputSymbolFile in reading state, got %+v", w.inp)
	}

	// Wait for background parse to finish WITHOUT running a frame yet.
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, _, _, ready, ok := w.FileEditor().Outline()
		if ok && ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for background outline parse")
		}
		select {
		case <-woken:
		case <-time.After(10 * time.Millisecond):
		}
	}

	// Press Enter before any frame updates sf.rows/sf.sel.
	s.press(port.KeyEnter, 0)
	s.frame()

	// Must never jump to declaration 0 (func Width on line 5): either refused
	// while reading was still shown (caret stays on 18) or jumped to caret's
	// declaration func Last (line 17).
	if got := s.caretLine(); got != 17 && got != 18 {
		t.Fatalf("Enter after background parse jumped to wrong line %d (func Width is line 5); want 17 (func Last) or 18 (refused)", got)
	}
}
