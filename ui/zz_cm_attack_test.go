package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

func cmGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// 1. Review rebuilt while the tab is open, including when HEAD moves in
// between without changing the open file on disk, and when the review tab
// is closed and focus returns.
func TestZZCMReviewRebuiltWhileTabOpen(t *testing.T) {
	ls := chgLines(10, "\n")
	now := append([]string{}, ls...)
	now[2] = "edited\n"
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"a.go": strings.Join(ls, ""),
		"b.go": "package b\nvar B = 1\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(strings.Join(now, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	w := l.W
	s.settle()
	s.until("review loaded", func() bool { return w.CodeView() && len(w.ReviewItems()) >= 1 && !w.Busy() })
	if got := chgMarked(w); got != "L3-L3" {
		t.Fatalf("initial marks %q, want L3-L3", got)
	}

	// Commit a.go so HEAD now matches a.go on disk, and also edit b.go so the
	// review rebuilds with a change on b.go. a.go on disk did not change.
	cmGit(t, root, "add", "a.go")
	cmGit(t, root, "commit", "-m", "commit a.go")
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package b\nvar B = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	loadsBefore := w.rv.loads
	w.Run(s.h, CmdReviewReload)
	s.until("review rebuilt", func() bool { return w.rv.loads > loadsBefore && !w.Busy() })
	s.settle()
	if got := chgMarked(w); got != "" {
		t.Fatalf("after review rebuilt against moved HEAD: marks %q, want empty", got)
	}

	// Now close the review tab and test FocusEvent refresh with HEAD moving.
	w.Run(s.h, CmdReviewPane)
	s.frame()
	w.Run(s.h, CmdTabClose)
	s.settle()
	if w.reviewShown() {
		t.Fatal("review tab still shown")
	}
	now[4] = "more\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(strings.Join(now, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("disk merge marks L5", func() bool { return chgMarked(w) == "L5-L5" })

	// Move HEAD to include L5, without touching a.go on disk, then blur+focus.
	cmGit(t, root, "add", "a.go")
	cmGit(t, root, "commit", "-m", "commit L5")
	w.Event(s.h, port.FocusEvent{Focused: false})
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if got := chgMarked(w); got != "" {
		t.Fatalf("after blur+focus with review closed: marks %q, want empty", got)
	}
}

// 2. Same file in two views (CmdTabSplit): one diff job on the tab, marks
// visible and updated in both views, and alt-F3 / alt-shift-F3 work in both panes.
func TestZZCMSameFileInTwoViews(t *testing.T) {
	ls := chgLines(20, "\n")
	now := append([]string{}, ls...)
	now[2] = "changed 2\n"
	now[14] = "changed 14\n"
	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, "")}, map[string]string{"a.go": strings.Join(now, "")}, "a.go")
	w := l.W
	tab := w.cur
	landed0 := tab.chg.landed

	w.Run(s.h, CmdTabSplit)
	s.settle()
	vL, vR := w.viewIn(tab, paneLeft), w.viewIn(tab, paneRight)
	if vL == nil || vR == nil {
		t.Fatalf("expected split views in both panes: L=%v R=%v", vL != nil, vR != nil)
	}
	if tab.chg.landed != landed0 {
		t.Fatalf("splitting ran another diff: landed %d -> %d", landed0, tab.chg.landed)
	}

	// Both editors paint Decor and LaneSpans with TickChange.
	snap := tab.doc.Buf.Snapshot()
	for name, ed := range map[string]*view.Editor{"left": vL.ed, "right": vR.ed} {
		var bars, ticks int
		for _, sp := range ed.Decor(snap, 0, snap.Text().Len()) {
			if sp.Tick == decor.TickChange && sp.Bar != 0 && sp.LineBg != 0 {
				bars++
			}
		}
		for _, sp := range ed.LaneSpans(snap) {
			if sp.Tick == decor.TickChange {
				ticks++
			}
		}
		if bars != 2 || ticks != 2 {
			t.Fatalf("%s view: %d bars, %d ticks; want 2, 2", name, bars, ticks)
		}
	}

	// Right pane has focus after split; test alt-F3 / alt-shift-F3 in paneRight.
	vR.ed.SelectRange(paneHost{s.h}, 0, 0)
	s.frame()
	s.driver().Press("alt-F3")
	s.frame()
	if got := vR.ed.TextView().Text.OffsetToPoint(vR.ed.Selections().Main().Head).Line + 1; got != 3 {
		t.Fatalf("right view alt-F3: line %d, want 3", got)
	}
	s.driver().Press("alt-shift-F3")
	s.frame()
	if got := vR.ed.TextView().Text.OffsetToPoint(vR.ed.Selections().Main().Head).Line + 1; got != 15 {
		t.Fatalf("right view alt-shift-F3 wrap: line %d, want 15", got)
	}

	// Edit in right view -> only one diff lands, both views see the new mark.
	landedBefore := tab.chg.landed
	if err := s.driver().GoTo("line 8\n"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("x")
	s.settle()
	if got := tab.chg.landed - landedBefore; got != 1 {
		t.Fatalf("one edit ran %d diffs across two views, want 1", got)
	}
	snap = tab.doc.Buf.Snapshot()
	for name, ed := range map[string]*view.Editor{"left": vL.ed, "right": vR.ed} {
		var bars int
		for _, sp := range ed.Decor(snap, 0, snap.Text().Len()) {
			if sp.Tick == decor.TickChange && sp.Bar != 0 {
				bars++
			}
		}
		if bars != 3 {
			t.Fatalf("%s view after edit: %d bars, want 3", name, bars)
		}
	}
}

// 3. Late diff answer after tab closed or buffer moved on: no stale marks, no panic.
func TestZZCMLateDiffAfterCloseOrMoveOn(t *testing.T) {
	ls := chgLines(15, "\n")
	now := append([]string{}, ls...)
	now[1] = "edited\n"
	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, ""), "b.go": "package b\n"}, map[string]string{"a.go": strings.Join(now, "")}, "a.go")
	w := l.W
	tabA := w.cur
	snapOld := tabA.doc.Buf.Snapshot()

	// Advance the buffer with an edit at line 10, then inject a late chgResult
	// from snapOld (as if an old diff landed after edits) while another diff is due.
	d := s.driver()
	if err := d.GoTo("line 9\n"); err != nil {
		t.Fatal(err)
	}
	d.Type("z")
	snapNew := tabA.doc.Buf.Snapshot()
	if snapNew.Rev() == snapOld.Rev() {
		t.Fatal("expected rev to advance")
	}
	w.mu.Lock()
	tabA.chg.res = &chgResult{
		rev:   snapOld.Rev(),
		spans: []chgRange{{snapOld.Text().LineStart(1), snapOld.Text().LineStart(2)}},
		ok:    true,
	}
	w.mu.Unlock()
	s.settle()
	if got := chgMarked(w); got != "L2-L2 L10-L10" {
		t.Fatalf("marks after late result + settle = %q, want L2-L2 L10-L10", got)
	}

	// Close with holds==0 (disk matches base; unsaved edit in buffer only), deliver
	// late res on the released tab, reopen a.go, and verify clean marks and no panic.
	ls2 := chgLines(15, "\n")
	l2 := chgLoopBare(t, map[string]string{"a.go": strings.Join(ls2, ""), "b.go": "package b\n"}, map[string]string{"a.go": strings.Join(ls2, ""), "b.go": "package b\n"}, "a.go")
	s2 := newSurface(t, l2.W)
	s2.settle()
	w2 := l2.W
	tabA2 := w2.cur
	s2.driver().Type("unsaved ")
	s2.settle()
	if got := chgMarked(w2); got != "L1-L1" {
		t.Fatalf("unsaved edit marks = %q, want L1-L1", got)
	}
	if err := w2.Open(s2.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s2.until("b.go active", func() bool { return w2.cur != nil && w2.cur.path == "b.go" })
	s2.settle()
	if err := w2.closeTabNow(s2.h, tabA2, true); err != nil {
		t.Fatalf("closeTabNow: %v", err)
	}
	s2.settle()
	if w2.tabs["a.go"] != nil {
		t.Fatalf("a.go still in w.tabs after closeTabNow (holds=%d)", tabA2.holds)
	}
	w2.mu.Lock()
	tabA2.chg.res = &chgResult{
		rev:   tabA2.chg.rev + 99,
		spans: []chgRange{{0, 5}},
		ok:    true,
	}
	w2.mu.Unlock()
	if err := w2.Open(s2.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s2.until("a.go reopened", func() bool { return w2.cur != nil && w2.cur.path == "a.go" })
	s2.settle()
	if got := chgMarked(w2); got != "" {
		t.Fatalf("reopened a.go marks = %q, want empty", got)
	}
}

// 4. Typing fast: coalescing/debounce keeps at most 1 job in flight, no job pile-up.
func TestZZCMTypingFastDebounceNoPileup(t *testing.T) {
	ls := chgLines(30, "\n")
	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, "")}, nil, "a.go")
	w := l.W
	tab := w.cur
	landedBefore := tab.chg.landed

	d := s.driver()
	if err := d.GoTo("line 5\n"); err != nil {
		t.Fatal(err)
	}
	// Type 25 characters in rapid succession, painting a frame between some of
	// them without settling, to exercise coalescing while a diff job runs.
	for i := range 25 {
		d.Type(string(rune('a' + i%26)))
		if i%5 == 0 {
			s.frame()
		}
	}
	s.settle()
	diffs := tab.chg.landed - landedBefore
	if diffs > 10 {
		t.Fatalf("25 rapid keystrokes triggered %d diffs (expected coalescing)", diffs)
	}
	if got := chgMarked(w); got != "L6-L6" {
		t.Fatalf("marks after fast typing = %q, want L6-L6", got)
	}
}

// 5. 600 KiB file: save-only re-diffing, and marks behaviour between saves
// (including removed-lines dot when typing at column 0 of the dotted line).
func TestZZCM600KiBSaveOnly(t *testing.T) {
	var b strings.Builder
	for i := range 12000 {
		fmt.Fprintf(&b, "line %05d padding text for size over 512 KiB here\n", i)
	}
	baseText := b.String()
	if len(baseText) <= chgLiveMax {
		t.Fatalf("setup: size %d <= chgLiveMax %d", len(baseText), chgLiveMax)
	}
	lines := strings.SplitAfter(baseText, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	diskLines := append([]string{}, lines...)
	// Delete line 20 (dot at ^L21) and modify line 30 (L31-L31).
	diskLines[30] = "changed line 30\n"
	diskLines = append(diskLines[:20], diskLines[21:]...)

	l, s := chgLoop(t, map[string]string{"big.go": baseText}, map[string]string{"big.go": strings.Join(diskLines, "")}, "big.go")
	w := l.W
	tab := w.cur
	if got := chgMarked(w); got != "^L21 L30-L30" {
		t.Fatalf("initial 600KiB marks = %q, want ^L21 L30-L30", got)
	}
	landed0 := tab.chg.landed

	// Edit line 5 (before ^L21 and L30) -> Modified() is true -> NO re-diff runs.
	d := s.driver()
	if err := d.GoTo("line 00005"); err != nil {
		t.Fatal(err)
	}
	d.Type("NEW\n")
	s.settle()
	if w.MarksSettling() {
		t.Fatal("600 KiB modified file still MarksSettling")
	}
	if tab.chg.landed != landed0 {
		t.Fatalf("600 KiB file re-diffed while modified: landed %d -> %d", landed0, tab.chg.landed)
	}
	// Existing marks shifted down by 1 line via at(snap); new line 6 not marked yet.
	if got := chgMarked(w); got != "^L22 L31-L31" {
		t.Fatalf("between saves marks = %q, want ^L22 L31-L31", got)
	}

	// Probe what happens to the removed-lines dot (^L22) when typing at column 0
	// of line 22 in a >512 KiB file between saves: at(snap) uses Bias: Right,
	// moving d.From past ls so decorBar draws the dot at bot instead of top!
	snap := tab.doc.Buf.Snapshot()
	l22Start := snap.Text().LineStart(21) // 0-based line 21 = L22
	tab.ed.SelectRange(paneHost{s.h}, l22Start, l22Start)
	s.frame()
	d.Type("Q")
	s.settle()
	snap2 := tab.doc.Buf.Snapshot()
	var dotOff int
	for _, sp := range w.changeMarks(tab, snap2, 0, snap2.Text().Len()) {
		if sp.Dot != 0 && sp.From == sp.To { // the removal's; a replaced range has one too (front, 2026-12-12)
			dotOff = sp.From
		}
	}
	if dotOff != snap2.Text().LineStart(21) {
		t.Errorf("600 KiB dot drifted off line start after typing at col 0: dotOff=%d, LineStart(21)=%d (decorBar draws at bottom of line instead of top)", dotOff, snap2.Text().LineStart(21))
	}

	// Save -> re-diffs and marks the edit at line 5-6 and line 22 as well.
	w.Run(s.h, CmdSave)
	s.until("save completes", func() bool { return !tab.doc.Modified() && !w.Busy() })
	s.settle()
	if tab.chg.landed <= landed0 {
		t.Fatalf("save did not trigger re-diff: landed %d <= %d", tab.chg.landed, landed0)
	}
	if got := chgMarked(w); !strings.Contains(got, "L6-L6") || !strings.Contains(got, "L22-L22") || !strings.Contains(got, "L31-L31") {
		t.Fatalf("after save marks = %q, expected L6-L6, L22-L22, L31-L31", got)
	}
}

// 6. Binary, CRLF, and UTF-8 BOM edge cases.
func TestZZCMBinaryCRLFAndBOM(t *testing.T) {
	t.Run("binary base gives no marks", func(t *testing.T) {
		l, _ := chgLoop(t, map[string]string{"bin.dat": "abc\x00def\n"}, map[string]string{"bin.dat": "abc\ndef\n"}, "bin.dat")
		if got := chgMarked(l.W); got != "" {
			t.Fatalf("binary base marked: %q", got)
		}
	})
	t.Run("invalid utf8 disk gives readOnly and no marks", func(t *testing.T) {
		l, _ := chgLoop(t, map[string]string{"bad.txt": "hello\n"}, map[string]string{"bad.txt": "hello\xff\n"}, "bad.txt")
		if got := chgMarked(l.W); got != "" {
			t.Fatalf("invalid UTF-8 read-only file marked: %q", got)
		}
	})
	t.Run("text base and NUL binary on disk should not diff as text", func(t *testing.T) {
		l, _ := chgLoop(t, map[string]string{"a.dat": "hello\nworld\n"}, map[string]string{"a.dat": "hello\x00world\n"}, "a.dat")
		if got := chgMarked(l.W); got != "" {
			t.Errorf("text base vs NUL-containing UTF-8 disk gave marks %q (review treats disk as Binary)", got)
		}
	})
	t.Run("CRLF base vs LF disk unchanged gives no marks", func(t *testing.T) {
		ls := chgLines(6, "\r\n")
		lf := chgLines(6, "\n")
		l, _ := chgLoop(t, map[string]string{"a.txt": strings.Join(ls, "")}, map[string]string{"a.txt": strings.Join(lf, "")}, "a.txt")
		if got := chgMarked(l.W); got != "" {
			t.Fatalf("CRLF vs LF only marked: %q", got)
		}
	})
	t.Run("UTF-8 BOM in both base and disk unchanged gives no marks", func(t *testing.T) {
		body := "\xef\xbb\xbfpackage p\nvar X = 1\n"
		l, _ := chgLoop(t, map[string]string{"bom.go": body}, map[string]string{"bom.go": body}, "bom.go")
		if got := chgMarked(l.W); got != "" {
			t.Fatalf("unchanged BOM file marked: %q", got)
		}
	})
	t.Run("nested path and trailing line removal at end", func(t *testing.T) {
		l, _ := chgLoop(t,
			map[string]string{"pkg/sub/a.go": "a\nb\nc\n"},
			map[string]string{"pkg/sub/a.go": "a\nb\n"},
			"pkg/sub/a.go",
		)
		if got := chgMarked(l.W); got != "^L3" {
			t.Fatalf("trailing line removal at end: marks %q, want ^L3", got)
		}
		l2, _ := chgLoop(t,
			map[string]string{"pkg/sub/b.go": "a\nb\nc"},
			map[string]string{"pkg/sub/b.go": "a\nb"},
			"pkg/sub/b.go",
		)
		if got := chgMarked(l2.W); got != "L2-L2" {
			t.Fatalf("no trailing newline removal at end: marks %q, want L2-L2", got)
		}
	})
}

// 7. File renamed against the base: review shows rename, tab at new path has no base.
func TestZZCMRenamedFileAgainstBase(t *testing.T) {
	ls := chgLines(30, "\n")
	now := append([]string{}, ls...)
	now[10] = "renamed edit\n"
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{"old.go": strings.Join(ls, "")}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "old.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.go"), []byte(strings.Join(now, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "new.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.settle()
	s.until("review loaded", func() bool { return l.W.CodeView() && len(l.W.ReviewItems()) > 0 && !l.W.Busy() })
	// Tab's own diff looks up new.go in base -> ErrNotInBase -> no marks, not all 30 lines marked.
	if got := chgMarked(l.W); got != "" {
		t.Fatalf("renamed file new.go marks = %q, want empty (no base at new.go)", got)
	}
}

// 8. Shallow clone / missing base blob: no hang or panic, and if HEAD moves
// to a commit whose blob is missing after marks existed, stale marks must not persist.
func TestZZCMShallowMissingBlob(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	baseText := strings.Join(chgLines(8, "\n"), "")
	if _, err := NewScratchWorkspace(root, map[string]string{"a.go": baseText, "b.go": "b\n"}); err != nil {
		t.Fatal(err)
	}
	// Remove loose blob for a.go in HEAD.
	blobID := cmGit(t, root, "rev-parse", "HEAD:a.go")
	if err := os.Remove(filepath.Join(root, ".git", "objects", blobID[:2], blobID[2:])); err != nil {
		t.Fatal(err)
	}
	disk := strings.Replace(baseText, "line 2\n", "edited\n", 1)
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(disk), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.settle()
	if got := chgMarked(l.W); got != "" {
		t.Fatalf("missing base blob marked %q, want empty", got)
	}

	// Now suppose a.go HAD marks from C0, then HEAD moves to C1 whose blob is missing.
	dir2 := t.TempDir()
	root2 := filepath.Join(dir2, "ws")
	if _, err := NewScratchWorkspace(root2, map[string]string{"a.go": baseText}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root2, "a.go"), []byte(disk), 0o644); err != nil {
		t.Fatal(err)
	}
	l2, err := OpenLoop(LoopOptions{Root: root2, Base: "HEAD", StateDir: filepath.Join(dir2, "state"), Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l2.Close() })
	s2 := newSurface(t, l2.W)
	s2.settle()
	if got := chgMarked(l2.W); got != "L3-L3" {
		t.Fatalf("setup C0 marks = %q, want L3-L3", got)
	}
	// Commit disk as C1, then delete C1's blob for a.go, then refocus.
	cmGit(t, root2, "add", "a.go")
	cmGit(t, root2, "commit", "-m", "C1")
	c1Blob := cmGit(t, root2, "rev-parse", "HEAD:a.go")
	if err := os.Remove(filepath.Join(root2, ".git", "objects", c1Blob[:2], c1Blob[2:])); err != nil {
		t.Fatal(err)
	}
	l2.W.Event(s2.h, port.FocusEvent{Focused: false})
	l2.W.Event(s2.h, port.FocusEvent{Focused: true})
	s2.settle()
	if got := chgMarked(l2.W); got != "" {
		t.Errorf("after HEAD moved to shallow/missing-blob commit C1, stale C0 marks remained: %q", got)
	}
}

// 9. Host thread (UI goroutine) never touches disk to read a blob or diff (R102).
func TestZZCMHostThreadR102(t *testing.T) {
	ls := chgLines(20, "\n")
	now := append([]string{}, ls...)
	now[3] = "changed\n"
	l := chgLoopBare(t, map[string]string{"a.go": strings.Join(ls, "")}, map[string]string{"a.go": strings.Join(now, "")}, "a.go")
	w := l.W
	s := newSurface(t, w)

	uiG := goid()
	var inUI atomic.Bool
	var mu sync.Mutex
	var hits []string
	stop := diskguard.Observe(func(op, path string) {
		if inUI.Load() && goid() == uiG {
			mu.Lock()
			hits = append(hits, op+" "+path)
			mu.Unlock()
		}
	})
	t.Cleanup(stop)

	runUI := func(fn func()) {
		inUI.Store(true)
		fn()
		inUI.Store(false)
	}
	runUI(func() { s.frame() })
	for end := time.Now().Add(10 * time.Second); w.MarksSettling(); {
		if time.Now().After(end) {
			t.Fatal("marks did not settle")
		}
		time.Sleep(time.Millisecond)
		runUI(func() { s.frame() })
	}
	runUI(func() {
		s.driver().Type("x")
		s.frame()
		w.Run(s.h, CmdChangeNext)
		s.frame()
		w.Event(s.h, port.FocusEvent{Focused: false})
		w.Event(s.h, port.FocusEvent{Focused: true})
		s.frame()
	})
	mu.Lock()
	defer mu.Unlock()
	if len(hits) > 0 {
		t.Fatalf("R102: UI/host goroutine touched disk: %v", hits)
	}
}

// 10. Keys free in standalone and both presets, no clash with Cmd-K, Cmd-1..9, Cmd-Opt-1..9.
func TestZZCMKeysFreeAndNoReservedClash(t *testing.T) {
	reserved := []string{"cmd-K"}
	for n := '1'; n <= '9'; n++ {
		reserved = append(reserved, "cmd-"+string(n), "cmd-alt-"+string(n))
	}
	check := func(name string, km Keymap) {
		t.Helper()
		for _, id := range []string{CmdChangeNext, CmdChangePrevious} {
			ks := km.Keys(id)
			if len(ks) == 0 {
				t.Errorf("%s: %s has no key", name, id)
			}
			for _, st := range ks {
				s := KeyString(st)
				if slices.Contains(reserved, s) {
					t.Errorf("%s: %s bound to reserved key %s", name, id, s)
				}
			}
		}
		if slices.Contains(km.Unbound(), CmdChangeNext) || slices.Contains(km.Unbound(), CmdChangePrevious) {
			t.Errorf("%s: change navigation unbound: %v", name, km.Unbound())
		}
	}
	check("standalone", StandaloneKeymap())
	var host []port.Stroke
	for _, s := range reserved {
		st, ok := ParseKey(s)
		if !ok {
			t.Fatalf("ParseKey(%q)", s)
		}
		host = append(host, st)
	}
	for _, p := range []Preset{PresetVSCode, PresetJetBrains} {
		km, err := HostKeymap(p, nil, host)
		if err != nil {
			t.Fatal(err)
		}
		check(p.String(), km)
	}
}

// 11. Marks next to comment marks and find hits: all decor spans compose cleanly.
func TestZZCMMarksNextToCommentsAndFind(t *testing.T) {
	ls := chgLines(15, "\n")
	now := append([]string{}, ls...)
	now[2] = "target comment line\n"
	now = append(now[:7], now[9:]...) // removed lines dot before L8
	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, "")}, map[string]string{"a.go": strings.Join(now, "")}, "a.go")
	w := l.W
	d := s.driver()
	// Comment on L3 (the changed line), and search for "comment".
	if err := d.GoTo("target comment"); err != nil {
		t.Fatal(err)
	}
	d.Press("cmd-K")
	s.frame()
	d.Type("review note")
	d.Press("enter")
	s.settle()

	d.Press("cmd-F")
	s.frame()
	d.Type("comment")
	s.settle()

	snap := w.cur.doc.Buf.Snapshot()
	decs := w.cur.ed.Decor(snap, 0, snap.Text().Len())
	var hasChgLineBg, hasChgBar, hasCommentBar, hasCommentBg, hasFindBg, hasDot bool
	chgBarIdx, commentBarIdx := -1, -1
	for i, sp := range decs {
		if sp.Tick == decor.TickChange && sp.LineBg != 0 && sp.Bar != 0 {
			hasChgLineBg, hasChgBar = true, true
			chgBarIdx = i
		}
		if sp.Dot != 0 && sp.Tick == decor.TickChange {
			hasDot = true
		}
		if sp.Tick == "" && sp.Bar != 0 && sp.Bg != 0 {
			hasCommentBar, hasCommentBg = true, true
			commentBarIdx = i
		}
		if sp.Tick == decor.TickFind && sp.Bg != 0 {
			hasFindBg = true
		}
	}
	if !hasChgLineBg || !hasChgBar || !hasCommentBar || !hasCommentBg || !hasFindBg || !hasDot {
		t.Fatalf("missing decor: chgBg=%v chgBar=%v commentBar=%v commentBg=%v findBg=%v dot=%v",
			hasChgLineBg, hasChgBar, hasCommentBar, hasCommentBg, hasFindBg, hasDot)
	}
	if commentBarIdx < chgBarIdx {
		t.Fatalf("comment bar (%d) painted before change bar (%d); comment bar should win", commentBarIdx, chgBarIdx)
	}

	// Scrollbar lane has both TickChange and TickFind.
	var tickChg, tickFind int
	for _, sp := range w.cur.ed.LaneSpans(snap) {
		switch sp.Tick {
		case decor.TickChange:
			tickChg++
		case decor.TickFind:
			tickFind++
		}
	}
	if tickChg < 2 || tickFind < 1 {
		t.Fatalf("lane ticks: change=%d find=%d", tickChg, tickFind)
	}
}
