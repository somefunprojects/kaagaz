package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

func (s *surface) replFiles() { s.chord('h', port.ModShift) }

// hookStore wraps a filestore.Store so tests can intercept Read/Replace per path.
type hookStore struct {
	filestore.Store
	mu        sync.Mutex
	onRead    func(ctx context.Context, name string)
	onReplace func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (bool, filestore.Result, error)
}

func (h *hookStore) Unwrap() filestore.Store { return h.Store }

func (h *hookStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	h.mu.Lock()
	fn := h.onRead
	h.mu.Unlock()
	if fn != nil {
		fn(ctx, name)
	}
	return h.Store.Read(ctx, name)
}

func (h *hookStore) Replace(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	h.mu.Lock()
	fn := h.onReplace
	h.mu.Unlock()
	if fn != nil {
		if handled, res, err := fn(ctx, name, expect, hash, content, opt); handled {
			return res, err
		}
	}
	return h.Store.Replace(ctx, name, expect, hash, content, opt)
}

// Promise 1: R86 keys (cmd-shift-H VS Code & standalone, cmd-shift-R JetBrains),
// seeding, adding replace line to open inputSearch, Tab/Shift-Tab and pointer
// switching, preserving lastSearch and lastRepl on close.
func TestReplaceFilesKeysAndSlot(t *testing.T) {
	vs, jb, sa := PresetKeymap(PresetVSCode), PresetKeymap(PresetJetBrains), StandaloneKeymap()
	kh, _ := ParseKey("cmd-shift-H")
	kr, _ := ParseKey("cmd-shift-R")
	if vs.Command(kh) != CmdReplaceInFiles {
		t.Fatalf("VS Code cmd-shift-H = %q, want %q", vs.Command(kh), CmdReplaceInFiles)
	}
	if sa.Command(kh) != CmdReplaceInFiles {
		t.Fatalf("standalone cmd-shift-H = %q, want %q", sa.Command(kh), CmdReplaceInFiles)
	}
	if jb.Command(kr) != CmdReplaceInFiles {
		t.Fatalf("JetBrains cmd-shift-R = %q, want %q", jb.Command(kr), CmdReplaceInFiles)
	}

	w, s, _ := newSearch(t)
	one := w.inputHeight()

	// Empty initial open: focus stays on search line.
	s.replFiles()
	s.frame()
	if w.inp == nil || w.inp.kind != inputSearch || !w.inp.repl || w.inp.onRepl || w.Focus() != "search" {
		t.Fatalf("open empty: inp=%v repl=%v onRepl=%v focus=%q", w.inp != nil, w.inp != nil && w.inp.repl, w.inp != nil && w.inp.onRepl, w.Focus())
	}
	if two := w.lay.inputBox.Dy(); two <= one {
		t.Fatalf("two-line height %v not greater than one-line %v", two, one)
	}

	// Type query, then press CmdReplaceInFiles again -> focuses replace line.
	s.typ("beta")
	s.replFiles()
	if !w.inp.onRepl || w.inp.query() != "beta" || w.inp.replText() != "" {
		t.Fatalf("re-trigger: onRepl=%v q=%q r=%q", w.inp.onRepl, w.inp.query(), w.inp.replText())
	}
	s.typ("BETA")

	// Tab / Shift-Tab switch lines.
	s.press(port.KeyTab, 0)
	if w.inp.onRepl {
		t.Fatal("Tab did not move to search line")
	}
	s.press(port.KeyTab, port.ModShift)
	if !w.inp.onRepl {
		t.Fatal("Shift-Tab did not move to replace line")
	}

	// Esc while focused on replace line must still save lastSearch as "beta" (not "BETA") and lastRepl as "BETA".
	s.press(port.KeyEscape, 0)
	if w.lastSearch != "beta" || w.lastRepl != "BETA" {
		t.Fatalf("after Esc: lastSearch=%q lastRepl=%q", w.lastSearch, w.lastRepl)
	}

	// One-line selection seeds search line and focuses replace line (carrying lastRepl).
	w.cur.ed.SelectRange(s.h, 0, 5) // "alpha"
	s.replFiles()
	if w.inp.query() != "alpha" || !w.inp.onRepl || w.inp.replText() != "BETA" {
		t.Fatalf("seeded: q=%q onRepl=%v r=%q", w.inp.query(), w.inp.onRepl, w.inp.replText())
	}
	s.press(port.KeyEscape, 0)

	// Open plain search first (cmd-shift-F), type query, then CmdReplaceInFiles adds replace line and focuses it.
	s.search()
	s.typ("gamma")
	s.replFiles()
	if w.inp == nil || w.inp.kind != inputSearch || !w.inp.repl || !w.inp.onRepl || w.inp.query() != "gamma" {
		t.Fatalf("upgrade from search: inp=%v repl=%v onRepl=%v q=%q", w.inp != nil, w.inp != nil && w.inp.repl, w.inp != nil && w.inp.onRepl, w.inp.query())
	}
	// Pressing cmd-shift-F while replace-in-files is open swaps back to search line.
	s.search()
	if w.inp.onRepl || !w.inp.repl {
		t.Fatalf("cmd-shift-F while replace-in-files open: onRepl=%v repl=%v", w.inp.onRepl, w.inp.repl)
	}

	// Pointer click on other line swaps focus.
	s.frame()
	other := w.lay.inputOther
	s.click(port.Point{X: (other.Min.X + other.Max.X) / 2, Y: (other.Min.Y + other.Max.Y) / 2}, 1)
	if !w.inp.onRepl {
		t.Fatal("click on replace line did not switch focus")
	}
}

// Attack 1 (Promise 2): Preview-before-apply & stale query invalidation.
func TestReplaceFilesPreviewBeforeApplyAndStaleInvalidation(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["beta"] = hits(false, false, "a.go:1", "a.go:2", "a.go:3", "b.go:1", "b.go:2")
	bPath := filepath.Join(w.cfg.Root, "b.go")
	origB, _ := os.ReadFile(bPath)

	s.replFiles()
	s.typ("beta")
	s.press(port.KeyTab, 0)
	s.typ("OMEGA")
	s.frame()

	// 1. Pressing cmd-alt-enter BEFORE previewing must NOT edit anything.
	s.replAll()
	s.settle()
	if w.Text() != searchA {
		t.Fatalf("open file edited before preview: %q", w.Text())
	}
	if got, _ := os.ReadFile(bPath); string(got) != string(origB) {
		t.Fatalf("disk file edited before preview: %q", string(got))
	}
	if !strings.Contains(boxSays(w), "preview") {
		t.Fatalf("expected preview-first message, got %q", boxSays(w))
	}

	// 2. Clicking "replace all" BEFORE previewing must NOT edit anything.
	a := w.lay.inputAll
	s.click(port.Point{X: (a.Min.X + a.Max.X) / 2, Y: (a.Min.Y + a.Max.Y) / 2}, 1)
	s.settle()
	if w.Text() != searchA {
		t.Fatalf("click replace-all edited before preview: %q", w.Text())
	}

	// 3. Pressing Enter in replace line triggers preview (does NOT apply!).
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.Text() != searchA {
		t.Fatalf("Enter in replace line applied instead of previewing")
	}
	if got := boxSays(w); !strings.Contains(got, "5 matches in 2 files") || !strings.Contains(got, "cmd-alt-enter") {
		t.Fatalf("unexpected preview summary: %q", got)
	}

	// 4. Editing the search query invalidates the preview immediately (even if reverted back!).
	s.press(port.KeyTab, 0) // to search line
	s.press(port.KeyEnd, 0)
	s.typ("x")
	s.frame()
	if boxSays(w) != "" {
		t.Fatalf("stale preview not cleared after query edit: %q", boxSays(w))
	}
	s.press(port.KeyBackspace, 0) // revert to "beta" without re-previewing
	s.replAll()
	s.settle()
	if w.Text() != searchA {
		t.Fatalf("applied against invalidated preview after query edit/revert")
	}
	if got, _ := os.ReadFile(bPath); string(got) != string(origB) {
		t.Fatalf("disk file edited against invalidated preview")
	}

	// 5. Re-preview, then edit replace line -> preview stays valid -> cmd-alt-enter applies!
	s.press(port.KeyEnter, 0)
	s.settle()
	s.press(port.KeyTab, 0) // to replace line
	s.w.inp.ed.SelectRange(s.h, 0, len(s.w.inp.ed.Text()))
	s.typ("ZETA")
	s.replAll()
	s.settle()

	if !strings.Contains(w.Text(), "alpha ZETA") || strings.Contains(w.Text(), "beta") {
		t.Fatalf("open file not replaced: %q", w.Text())
	}
	if got, _ := os.ReadFile(bPath); string(got) != "ZETA one\nZETA two\n" {
		t.Fatalf("disk file not replaced: %q", string(got))
	}
	if got := boxSays(w); !strings.Contains(got, "replaced 5 in 2 files") {
		t.Fatalf("summary = %q", got)
	}
}

// Promise 2 edge cases: 0 matches, no search service, \r/\n refusal, truncation coverage.
func TestReplaceFilesPreviewEdgeCases(t *testing.T) {
	w, s, f := newSearch(t)

	// 1. 0 matches -> says "no matches for …" and refuses apply.
	f.res["zzz"] = wire.LookupResult{Layer: wire.LayerIndex}
	s.replFiles()
	s.typ("zzz")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "no matches for") {
		t.Fatalf("0 matches: %q", got)
	}
	s.replAll()
	s.settle()
	if w.Text() != searchA {
		t.Fatal("0 matches modified file")
	}

	// 2. Truncated search -> preview shows coverage note.
	res := hits(false, false, "a.go:1")
	res.Truncated = true
	res.Groups[0].Count = 999
	f.res["alpha"] = res
	w.inp.findLine().ReplaceText(0, len(w.inp.query()), "alpha")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "1 match in 1 file") || !strings.Contains(got, "truncated") {
		t.Fatalf("truncated preview: %q", got)
	}

	// 3. Newline in replacement refused with plain sentence.
	s.press(port.KeyTab, 0)
	w.inp.replLine().ReplaceText(0, len(w.inp.replText()), "line1\nline2")
	s.replAll()
	s.settle()
	if !strings.Contains(boxSays(w), "line break") || w.Text() != searchA {
		t.Fatalf("newline replacement not refused: %q", boxSays(w))
	}
	w.inp.replLine().ReplaceText(0, len(w.inp.replText()), "ok")

	// 4. Newline in query refused with plain sentence.
	w.inp.findLine().ReplaceText(0, len(w.inp.query()), "a\nb")
	s.press(port.KeyEnter, 0)
	s.settle()
	if !strings.Contains(boxSays(w), "line break") {
		t.Fatalf("newline query not refused: %q", boxSays(w))
	}

	// 5. No search service wired -> plain honest sentence.
	w.searchSvc.Store(nil)
	w.inp.findLine().ReplaceText(0, len(w.inp.query()), "alpha")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "no lookup service") {
		t.Fatalf("nil searchSvc: %q", got)
	}
}

// Attack 2 (Promise 2 & 3 + R95): Open dirty file with added & removed matches.
// Preview counts live buffer accurately, apply edits in-memory (one undo group,
// Cmd-Z undoes it, Modified() == true, disk untouched until saved).
func TestReplaceFilesOpenDirtyFileAndUndo(t *testing.T) {
	w, s, f := newSearch(t)
	aPath := filepath.Join(w.cfg.Root, "a.go")
	origDiskA, _ := os.ReadFile(aPath)

	// Edit open a.go in-memory: remove all "beta", add two "unsavedNeedle" (not on disk!).
	w.cur.ed.ReplaceText(0, len(w.Text()), "unsavedNeedle one\nunsavedNeedle two\n")
	s.frame()
	if !w.cur.doc.Modified() {
		t.Fatal("premise: a.go should be modified")
	}

	// Fake search still has stale disk hits for "beta" in a.go AND b.go, and NO hits for "unsavedNeedle".
	f.res["beta"] = hits(false, false, "a.go:1", "a.go:2", "a.go:3", "b.go:1", "b.go:2")
	f.res["unsavedNeedle"] = wire.LookupResult{Layer: wire.LayerIndex}

	// Case A: "beta" was removed from open a.go -> preview must count ONLY b.go (2 matches in 1 file)!
	s.replFiles()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "2 matches in 1 file") {
		t.Fatalf("dirty removal preview: got %q, want 2 matches in 1 file", got)
	}

	// Case B: "unsavedNeedle" exists ONLY in open dirty a.go -> preview must count 2 matches in 1 file!
	w.inp.findLine().ReplaceText(0, len(w.inp.query()), "unsavedNeedle")
	s.press(port.KeyTab, 0)
	s.typ("REPLACED")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "2 matches in 1 file") {
		t.Fatalf("dirty addition preview: got %q, want 2 matches in 1 file", got)
	}

	groupsBefore := humanGroups(w.cur.doc)
	s.replAll()
	s.settle()
	if w.Text() != "REPLACED one\nREPLACED two\n" {
		t.Fatalf("open dirty buffer not replaced: %q", w.Text())
	}
	if !w.cur.doc.Modified() {
		t.Fatal("R95: Modified() must be true after in-memory replace")
	}
	if gotDisk, _ := os.ReadFile(aPath); string(gotDisk) != string(origDiskA) {
		t.Fatalf("disk file a.go was touched for open buffer: %q", string(gotDisk))
	}
	if humanGroups(w.cur.doc) != groupsBefore+1 {
		t.Fatalf("expected 1 undo group added, got %d -> %d", groupsBefore, humanGroups(w.cur.doc))
	}

	// Close box and Cmd-Z undoes the whole file's replace in one step.
	s.press(port.KeyEscape, 0)
	s.frame()
	s.chord('z', 0)
	if w.Text() != "unsavedNeedle one\nunsavedNeedle two\n" {
		t.Fatalf("Cmd-Z did not undo replace in one step: %q", w.Text())
	}
}

// Attack 3 (Promise 3): Unopened file concurrent conflict (ErrChanged) and
// ErrUnknownOutcome are caught and reported honestly without overwriting.
func TestReplaceFilesConcurrentConflictAndUnknownOutcome(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go":        "package a\n",
		"conflict.go": "needle one\n",
		"unknown.go":  "needle two\n",
		"ok.go":       "needle three\n",
	})
	hs := &hookStore{Store: w.cfg.Store}
	w.cfg.Store = hs

	conflictPath := filepath.Join(w.cfg.Root, "conflict.go")
	unknownPath := filepath.Join(w.cfg.Root, "unknown.go")
	okPath := filepath.Join(w.cfg.Root, "ok.go")

	var mutatedOnce atomic.Bool
	hs.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, content []byte, opt filestore.Options) (bool, filestore.Result, error) {
		switch name {
		case conflictPath:
			if mutatedOnce.CompareAndSwap(false, true) {
				// Simulate another process changing the file on disk between Read and Replace!
				_ = os.WriteFile(conflictPath, []byte("concurrently modified on disk\n"), 0o644)
			}
			return false, filestore.Result{}, nil // fall through to real Local.Replace -> ErrChanged
		case unknownPath:
			return true, filestore.Result{}, filestore.ErrUnknownOutcome
		}
		return false, filestore.Result{}, nil
	}

	f.res["needle"] = hits(false, false, "conflict.go:1", "unknown.go:1", "ok.go:1")

	s.replFiles()
	s.typ("needle")
	s.press(port.KeyTab, 0)
	s.typ("DONE")
	s.press(port.KeyEnter, 0)
	s.settle()
	s.replAll()
	s.settle()

	// ok.go succeeded, conflict.go was NOT overwritten, and both failures are reported honestly.
	if got, _ := os.ReadFile(okPath); string(got) != "DONE three\n" {
		t.Fatalf("ok.go = %q", string(got))
	}
	if got, _ := os.ReadFile(conflictPath); string(got) != "concurrently modified on disk\n" {
		t.Fatalf("conflict.go was overwritten! got %q", string(got))
	}
	if got, _ := os.ReadFile(unknownPath); string(got) != "needle two\n" {
		t.Fatalf("unknown.go = %q", string(got))
	}
	got := boxSays(w)
	for _, want := range []string{"replaced 1 in 1 file", "2 failed:", "conflict.go (changed on disk)", "unknown.go (outcome unknown)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary %q missing %q", got, want)
		}
	}
}

// Attack 4 (Promise 3): Binary, invalid UTF-8, read-only open file, read-only
// disk file, outside-workspace path, and symlink escape are refused per-file
// while valid files succeed.
func TestReplaceFilesRefusesUnsafeAndSpecialFiles(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go":   "needle \xff\xfe open\n", // invalid UTF-8 -> opens read-only!
		"ok.go":  "needle valid\n",
		"ro.go":  "needle readonly\n",
		"bin.go": "needle\x00binary\n",
		"bad.go": "needle \xff\xfe invalid\n",
	})
	if w.cur.doc.ReadOnlyReason() == "" {
		t.Fatal("premise: invalid UTF-8 a.go should open read-only")
	}
	origOpenText := w.Text()
	// Create an outside file + a symlink inside workspace pointing outside.
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.go")
	if err := os.WriteFile(outsideFile, []byte("needle outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(w.cfg.Root, "escape.go")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}
	// Make ro.go read-only on disk.
	roPath := filepath.Join(w.cfg.Root, "ro.go")
	if err := os.Chmod(roPath, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roPath, 0o644) })

	f.res["needle"] = wire.LookupResult{
		Layer: wire.LayerIndex,
		Groups: []wire.HitGroup{{
			Group: "code",
			Hits: []wire.LookupHit{
				{Path: "ok.go", Line: 1, Col: 1},
				{Path: "ro.go", Line: 1, Col: 1},
				{Path: "bin.go", Line: 1, Col: 1},
				{Path: "bad.go", Line: 1, Col: 1},
				{Path: "escape.go", Line: 1, Col: 1},
				{Path: "../outside.go", Line: 1, Col: 1},
				{Path: outsideFile, Line: 1, Col: 1, External: true},
			},
		}},
	}

	s.replFiles()
	s.typ("needle")
	s.press(port.KeyTab, 0)
	s.typ("FIXED")
	s.press(port.KeyEnter, 0)
	s.settle()
	s.replAll()
	s.settle()

	if got, _ := os.ReadFile(filepath.Join(w.cfg.Root, "ok.go")); string(got) != "FIXED valid\n" {
		t.Fatalf("ok.go = %q", string(got))
	}
	if w.Text() != origOpenText {
		t.Fatalf("read-only open a.go was modified: %q", w.Text())
	}
	if got, _ := os.ReadFile(roPath); string(got) != "needle readonly\n" {
		t.Fatalf("read-only disk ro.go was modified: %q", string(got))
	}
	if got, _ := os.ReadFile(outsideFile); string(got) != "needle outside\n" {
		t.Fatalf("outside file was modified via symlink or traversal: %q", string(got))
	}
	got := boxSays(w)
	for _, want := range []string{
		"replaced 1 in 1 file",
		"bin.go (binary)",
		"bad.go (not UTF-8)",
		"escape.go (outside workspace)",
		"../outside.go (outside workspace)",
		"a.go (",
		"ro.go (read-only)",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary %q missing %q", got, want)
		}
	}
}

// Attack 3b: File opened between preview and apply is routed through open-file
// in-memory path instead of being clobbered on disk.
func TestReplaceFilesOpenedBetweenPreviewAndApply(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1", "b.go:2")
	bPath := filepath.Join(w.cfg.Root, "b.go")

	s.replFiles()
	s.typ("beta")
	s.press(port.KeyTab, 0)
	s.typ("NEW")
	s.press(port.KeyEnter, 0)
	s.settle()

	// Now user opens b.go between preview and apply (in background via Load so box stays open).
	done := make(chan error, 1)
	go func() {
		done <- w.Load(context.Background(), "b.go")
	}()
	s.until("b.go loaded", func() bool {
		s.frame()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Load b.go: %v", err)
			}
			return true
		default:
			return false
		}
	})
	bTab := w.tabs["b.go"]
	if bTab == nil {
		t.Fatal("premise: b.go should be in w.tabs")
	}

	s.replAll()
	s.settle()

	// b.go must be edited in-memory (Modified() == true) and disk untouched!
	if got := bTab.doc.Buf.Snapshot().Text().String(); got != "NEW one\nNEW two\n" {
		t.Fatalf("b.go buffer = %q", got)
	}
	if !bTab.doc.Modified() {
		t.Fatal("b.go should be modified in memory")
	}
	if gotDisk, _ := os.ReadFile(bPath); string(gotDisk) != "beta one\nbeta two\n" {
		t.Fatalf("b.go disk was clobbered while open: %q", string(gotDisk))
	}
}

// Attack 6: Standard axes — Esc cancels in-flight preview, Busy() never leaks,
// double-pressing cmd-alt-enter during apply does not double-apply, narrow
// layout fits, Unicode smart-case + control char sanitization.
func TestReplaceFilesAxesCancelBusyDoubleApplyNarrowUnicode(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go": "café CAFÉ one\n",
		"b.go": "café CAFÉ two\n",
	})
	// 1. Esc cancels in-flight preview & Busy() returns false with no leaked w.checks.
	gate := make(chan struct{})
	f.gate["café"] = gate
	f.res["café"] = hits(false, false, "a.go:1", "b.go:1")

	s.replFiles()
	s.typ("café")
	s.press(port.KeyEnter, 0)
	if !w.Busy() {
		t.Fatal("Busy() should be true during in-flight preview")
	}
	s.press(port.KeyEscape, 0)
	close(gate)
	s.settle()
	if w.Busy() {
		t.Fatal("Busy() leaked after Esc cancelled preview")
	}
	if w.inp != nil {
		t.Fatal("box reopened after Esc")
	}

	// 2. Double-pressing cmd-alt-enter during in-flight disk apply does not double-apply,
	//    and Busy() reflects in-flight apply without leaking.
	delete(f.gate, "café")
	hs := &hookStore{Store: w.cfg.Store}
	w.cfg.Store = hs
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var replaceCalls atomic.Int32
	hs.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, content []byte, opt filestore.Options) (bool, filestore.Result, error) {
		replaceCalls.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return false, filestore.Result{}, nil
	}

	s.replFiles()
	// Query seeded from lastSearch ("café"), focused on replace line.
	s.typ("tea")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "4 matches in 2 files") {
		t.Fatalf("unicode case-folding preview = %q, want 4 matches in 2 files", got)
	}
	s.replAll()
	if !w.Busy() {
		t.Fatal("Busy() should be true during in-flight disk apply")
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for disk apply")
	}
	// Second cmd-alt-enter while apply is in flight must be ignored.
	s.replAll()
	close(release)
	s.settle()
	if w.Busy() {
		t.Fatal("Busy() leaked after disk apply completed")
	}
	if replaceCalls.Load() != 1 {
		t.Fatalf("Store.Replace called %d times, want 1", replaceCalls.Load())
	}
	// Verify both lowercase "café" and uppercase "CAFÉ" were replaced (Unicode smart-case).
	if w.Text() != "tea tea one\n" {
		t.Fatalf("open a.go = %q, want %q", w.Text(), "tea tea one\n")
	}
	if got, _ := os.ReadFile(filepath.Join(w.cfg.Root, "b.go")); string(got) != "tea tea two\n" {
		t.Fatalf("disk b.go = %q, want %q", string(got), "tea tea two\n")
	}

	// 3. Narrow-width layout: inputText, inputOther, and inputAll all remain visible inside inputBox.
	for _, width := range []float32{240, 360, 500} {
		s.size = port.Point{X: width, Y: 400}
		s.frame()
		if w.lay.inputText.Dx() < w.th.Space.Side || w.lay.inputOther.Dx() < w.th.Space.Side || w.lay.inputAll.Dx() <= 0 {
			t.Fatalf("width %v: lines %v %v all %v", width, w.lay.inputText, w.lay.inputOther, w.lay.inputAll)
		}
		if w.lay.inputOther.Max.Y > w.lay.inputBox.Max.Y || w.lay.inputText.Max.Y > w.lay.inputBox.Max.Y {
			t.Fatalf("width %v: line outside inputBox %v", width, w.lay.inputBox)
		}
	}

	// 4. Control chars / ANSI escape in filename are sanitized in per-file summary.
	s.size = port.Point{X: 800, Y: 600}
	hs.onReplace = nil
	f.res["tea"] = wire.LookupResult{
		Layer: wire.LayerIndex,
		Groups: []wire.HitGroup{{
			Group: "code",
			Hits:  []wire.LookupHit{{Path: "../evil\x1b[31m\nfile.go", Line: 1, Col: 1}},
		}},
	}
	w.inp.findLine().ReplaceText(0, len(w.inp.query()), "tea")
	w.inp.replLine().ReplaceText(0, len(w.inp.replText()), "coffee")
	s.press(port.KeyEnter, 0)
	s.settle()
	s.replAll()
	s.settle()
	if got := boxSays(w); strings.ContainsAny(got, "\x1b\n\r") {
		t.Fatalf("unsanitized control chars in summary: %q", got)
	}
}

func TestReplaceFilesConflictedTabSkippedAndCleanDiskReplaced(t *testing.T) {
	t.Run("conflict_at_preview", func(t *testing.T) {
		w, s, f := newSearchIn(t, map[string]string{"a.go": searchA, "b.go": "alpha one\nbeta two\n"})
		doc := w.cur.doc
		w.FileEditor().ReplaceText(0, 0, "// mine\n")
		s.frame()
		if err := os.Remove(doc.Path); err != nil {
			t.Fatal(err)
		}
		doc.CheckDisk()
		s.settle()
		if !doc.DiskConflict() {
			t.Fatal("setup: expected DiskConflict on a.go")
		}
		textAtConflict := w.Text()

		f.res["alpha"] = hits(false, false, "a.go:2", "b.go:1")
		s.replFiles()
		s.typ("alpha")
		s.press(port.KeyTab, 0)
		s.typ("ALPHA")
		s.press(port.KeyEnter, 0)
		s.settle()

		gotPreview := boxSays(w)
		if !strings.Contains(gotPreview, "1 match in 1 file") || !strings.Contains(gotPreview, "1 conflicted") {
			t.Fatalf("preview = %q, want 1 match in 1 file and 1 conflicted", gotPreview)
		}

		s.replAll()
		s.settle()

		if w.Text() != textAtConflict {
			t.Fatalf("conflicted tab a.go modified:\ngot:  %q\nwant: %q", w.Text(), textAtConflict)
		}
		if got := boxSays(w); !strings.Contains(got, "replaced 1 in 1 file") || !strings.Contains(got, "a.go (disk conflict)") {
			t.Fatalf("summary = %q", got)
		}
		if diskB, _ := os.ReadFile(filepath.Join(w.cfg.Root, "b.go")); !strings.Contains(string(diskB), "ALPHA") {
			t.Fatalf("unopened b.go was not replaced: %q", string(diskB))
		}
	})

	t.Run("conflict_between_preview_and_apply", func(t *testing.T) {
		w, s, f := newSearchIn(t, map[string]string{"a.go": searchA, "b.go": "alpha one\nbeta two\n"})
		doc := w.cur.doc
		w.FileEditor().ReplaceText(0, 0, "// mine\n")
		s.frame()

		f.res["alpha"] = hits(false, false, "a.go:2", "b.go:1")
		s.replFiles()
		s.typ("alpha")
		s.press(port.KeyTab, 0)
		s.typ("ALPHA")
		s.press(port.KeyEnter, 0)
		s.settle()

		if err := os.Remove(doc.Path); err != nil {
			t.Fatal(err)
		}
		doc.CheckDisk()
		s.settle()
		if !doc.DiskConflict() {
			t.Fatal("setup: expected DiskConflict on a.go")
		}
		textAtConflict := w.Text()

		s.replAll()
		s.settle()

		if w.Text() != textAtConflict {
			t.Fatalf("conflicted tab a.go modified:\ngot:  %q\nwant: %q", w.Text(), textAtConflict)
		}
		if got := boxSays(w); !strings.Contains(got, "replaced 1 in 1 file") || !strings.Contains(got, "a.go (disk conflict)") {
			t.Fatalf("summary = %q", got)
		}
		if diskB, _ := os.ReadFile(filepath.Join(w.cfg.Root, "b.go")); !strings.Contains(string(diskB), "ALPHA") {
			t.Fatalf("unopened b.go was not replaced: %q", string(diskB))
		}
	})
}
