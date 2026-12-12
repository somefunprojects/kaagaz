package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

type perfCountShaper struct {
	inner testShaper
	calls int
}

func (s *perfCountShaper) FontMetrics(f port.FontSpec) port.Metrics {
	return s.inner.FontMetrics(f)
}

func (s *perfCountShaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	s.calls++
	return s.inner.ShapeLine(text, runs)
}

type perfHost struct {
	testHost
	invalidateAt []time.Time
}

func (h *perfHost) InvalidateAt(at time.Time) {
	h.invalidateAt = append(h.invalidateAt, at)
}

// syntheticMassiveChangeSet builds a ChangeSet with nFiles changed Go files,
// each with ~30 changed lines (~15,000 changed lines for 500 files).
func syntheticMassiveChangeSet(dir string, nFiles int) *changeset.ChangeSet {
	files := make([]*changeset.FileChange, 0, nFiles)
	for i := 0; i < nFiles; i++ {
		rel := fmt.Sprintf("pkg%02d/file_%04d.go", i/25, i)
		var oldB, newB strings.Builder
		fmt.Fprintf(&oldB, "package pkg%02d\n\nfunc F%04d() int {\n", i/25, i)
		fmt.Fprintf(&newB, "package pkg%02d\n\nfunc F%04d() int {\n", i/25, i)
		for l := 0; l < 30; l++ {
			fmt.Fprintf(&oldB, "\tv%d := %d\n", l, l)
			fmt.Fprintf(&newB, "\tv%d := %d + 1\n", l, l)
		}
		oldB.WriteString("\treturn v0\n}\n")
		newB.WriteString("\treturn v0\n}\n")
		oldBytes := []byte(oldB.String())
		newBytes := []byte(newB.String())
		res, _ := diffcore.Diff(context.Background(), bytetext.New(oldBytes), bytetext.New(newBytes), diffcore.Options{})
		files = append(files, &changeset.FileChange{
			Status:  changeset.Modified,
			OldPath: rel,
			NewPath: rel,
			Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldBytes, Size: int64(len(oldBytes))},
			New:     changeset.Entry{Mode: changeset.ModeFile, Data: newBytes, Size: int64(len(newBytes))},
			Changes: []changeset.Change{{
				Kind:  changeset.KindHunk,
				Path:  rel,
				Hunks: res.Hunks,
			}},
		})
	}
	return &changeset.ChangeSet{
		Dir:   dir,
		Base:  changeset.Rev{Spec: "HEAD", ID: "0000000000000000000000000000000000000001", Tree: "0000000000000000000000000000000000000001", Source: changeset.SourceRepository},
		Files: files,
	}
}

func TestMassiveDiffReviewPerfAndPromises(t *testing.T) {
	loadbudget.Watch(t)
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainFile, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const nFiles = 500
	cs := syntheticMassiveChangeSet(dir, nFiles)

	var loads atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{}, 1)

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	marks := reviewdoc.NewMemStore()

	w, err := New(Config{
		Root:  dir,
		Base:  "HEAD",
		Book:  book,
		Marks: marks,
		Port:  fake.New(),
		ReviewLoad: func(ctx context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			loads.Add(1)
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			return cs, nil, nil
		},
		Strict: true,
	}, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	w.SetWake(func() {})

	h := &perfHost{}
	c := &testCanvas{keep: true}
	sh := &perfCountShaper{inner: testShaper{W: 8}}
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	size := port.Point{X: 1200, Y: 900}

	runFrame := func() time.Duration {
		now = now.Add(16 * time.Millisecond)
		h.invalidateAt = nil
		c.texts = c.texts[:0]
		c.fills = 0
		sh.calls = 0
		t0 := time.Now()
		w.Frame(h, port.FrameInfo{Now: now, Size: size, Scale: 1}, c, sh)
		return time.Since(t0)
	}
	// built: frames until the code view's build is in (R102 lays a build
	// out a slice a frame, bounded in time: a slow machine, -race, takes
	// more than one frame for what one frame did here before)
	built := func() {
		runFrame()
		for i := 0; w.codeBuilding() && i < 10000; i++ {
			runFrame()
		}
		if w.codeBuilding() {
			t.Fatal("the code view's build never ended")
		}
	}

	// Promise 1: Close the review tab before any frame; startup, typing, saving,
	// and framing do ZERO review loading, ZERO docview flattening, ZERO reviewcomp.Update,
	// and w.Busy() is false.
	rvTab := w.reviewTab()
	if rvTab == nil {
		t.Fatal("expected review tab initially")
	}
	w.closeReviewNow(h, w.whereIs(rvTab), rvTab)
	for i := 0; i < 3; i++ {
		if d := runFrame(); d > loadbudget.Budget(50*time.Millisecond) {
			t.Fatalf("closed-review frame %d took %v", i, d)
		}
	}
	if got := loads.Load(); got != 0 {
		t.Fatalf("ReviewLoad ran %d times with review tab closed; want 0", got)
	}
	if w.Busy() {
		t.Fatal("w.Busy() is true with review tab closed; want false")
	}
	if w.rv.code.src.Current().Doc != nil {
		t.Fatal("reviewcomp built a snapshot while review tab was closed")
	}
	// Type into main.go while review tab is closed.
	w.Event(h, port.KeyEvent{Text: "x"})
	if d := runFrame(); d > loadbudget.Budget(50*time.Millisecond) {
		t.Fatalf("typing frame with closed review took %v", d)
	}
	if got := loads.Load(); got != 0 {
		t.Fatalf("ReviewLoad ran after typing with review tab closed: %d", got)
	}

	// Promise 3 & 4: Reopen review tab -> triggers load, paints animated spinner
	// + "Loading review…" and schedules InvalidateAt while loading.
	w.toReview(h)
	runFrame()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("reopening review tab did not start ReviewLoad")
	}
	// Paint while loading is in flight.
	runFrame()
	if !w.rv.loading || w.rv.shown != nil {
		t.Fatalf("expected loading=true shown=nil, got loading=%v shown=%v", w.rv.loading, w.rv.shown != nil)
	}
	if len(h.invalidateAt) == 0 {
		t.Fatal("expected InvalidateAt while loading spinner is active")
	}
	sawLoadingText := false
	for _, txt := range c.texts {
		if strings.Contains(txt, "Loading review") {
			sawLoadingText = true
			break
		}
	}
	if !sawLoadingText {
		t.Fatalf("expected 'Loading review…' painted while loading, got %v", c.texts)
	}

	// Let the massive 500-file load finish.
	close(gate)
	deadline := time.Now().Add(15 * time.Second)
	for w.rv.shown == nil && time.Now().Before(deadline) {
		runFrame()
		if w.rv.shown == nil {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if w.rv.shown == nil {
		t.Fatal("massive review did not finish loading")
	}
	if got := len(w.rv.shown.Items); got != nFiles {
		t.Fatalf("expected %d review items, got %d", nFiles, got)
	}

	// Promise 2: Frame 1 and steady-state frames are fast, viewport-bounded,
	// and docview flat text is NEVER eagerly built during frames.
	if !w.rv.textDirty {
		t.Fatal("expected rv.textDirty == true after load (lazy docview flattening)")
	}
	// Settle any async file reads from the first 64 live files.
	for i := 0; i < 30 && w.Busy(); i++ {
		runFrame()
		time.Sleep(2 * time.Millisecond)
	}
	built()
	// Clear shape cache by stepping a fresh frame to measure Frame 1 / steady-state.
	w.rv.code.list.SetTheme(w.th)
	dFrame1 := runFrame()
	shapeFrame1 := sh.calls
	edsMade := w.rv.code.list.EditorsMade()
	t.Logf("500-file diff: Frame 1 = %v (ShapeLine=%d, EditorsMade=%d)", dFrame1, shapeFrame1, edsMade)

	if shapeFrame1 > 500 {
		t.Fatalf("Frame 1 shaped %d lines for %d files; expected viewport-bounded", shapeFrame1, nFiles)
	}
	if edsMade > 40 {
		t.Fatalf("Frame 1 made %d editors; expected viewport-bounded", edsMade)
	}
	if dFrame1 > loadbudget.Budget(150*time.Millisecond) {
		t.Fatalf("Frame 1 took %v; expected < %v", dFrame1, loadbudget.Budget(150*time.Millisecond))
	}

	// Promise 3 (idle): after loading finishes, spinner stops calling InvalidateAt.
	// Run a couple frames to let any msg/lane ticks settle.
	w.msg = ""
	for i := 0; i < 5; i++ {
		dSteady := runFrame()
		if dSteady > loadbudget.Budget(100*time.Millisecond) {
			t.Fatalf("steady frame %d took %v", i, dSteady)
		}
	}
	if len(h.invalidateAt) != 0 {
		t.Fatalf("expected 0 InvalidateAt calls at idle after loading finished, got %d (%v)", len(h.invalidateAt), h.invalidateAt)
	}

	// Promise 5: Base files were NOT attached for 500 files with 0 base comments.
	if len(w.baseAttached) != 0 {
		t.Fatalf("expected 0 base files attached when Book has 0 base comments, got %d", len(w.baseAttached))
	}

	// Promise 6: Scroll to a lazy read-only copy item past MaxFiles (file #400),
	// paint it, verify Unseen/Receipt/Mark (R55/R84) and auto-fold (R69a).
	snap := w.rv.code.src.Current()
	targetItem := w.rv.shown.Items[400]
	headID, ok := snap.Head(targetItem.Content)
	if !ok {
		t.Fatal("missing head for item 400")
	}
	texts := snap.Texts(targetItem.Content)
	if len(texts) != 1 {
		t.Fatalf("expected 1 text item for copy item 400, got %d", len(texts))
	}
	w.rv.code.list.ScrollToItem(headID)
	runFrame()
	// Mark it reviewed via codeAction (R55/R84) and verify auto-fold (R69a) + FoldedLines (R70).
	w.codeAction(h, headID, "mark")
	built()
	if got, ok := w.rv.shown.Item(targetItem.Content); !ok || !(got.State == reviewdoc.Reviewed) {
		t.Fatalf("expected item 400 to be marked after mark action, state=%v", got.State)
	}
	// Fold and unfold the lazy copy item explicitly; verify FoldedLines > 30 (not 1).
	w.setFolds(true, targetItem.Content)
	built()
	snapAfterFold := w.rv.code.src.Current()
	if hid, ok := snapAfterFold.Head(targetItem.Content); ok {
		for i := 0; i < snapAfterFold.Len(); i++ {
			it := snapAfterFold.Item(i)
			if it.ID == hid && it.Head != nil {
				foundLines := false
				for _, cell := range it.Head.Cells {
					if strings.HasSuffix(cell.Text, " lines") && cell.Text != "1 lines" {
						foundLines = true
					}
				}
				if !foundLines {
					t.Fatalf("folded lazy copy header missing exact line count: %+v", it.Head.Cells)
				}
				break
			}
		}
	}
	w.setFolds(false, targetItem.Content)
	built()

	// Narrow width check (wrapping headers on massive diff stays fast).
	size = port.Point{X: 360, Y: 900}
	if dNarrow := runFrame(); dNarrow > loadbudget.Budget(100*time.Millisecond) {
		t.Fatalf("narrow width frame took %v", dNarrow)
	}
	size = port.Point{X: 1200, Y: 900}

	// Verify ReviewText() and ReviewItems() still build accurately on demand.
	rvText := w.ReviewText()
	if !strings.Contains(rvText, "pkg00/file_0000.go") || !strings.Contains(rvText, "file_0499.go") {
		t.Fatalf("ReviewText missing expected files (len=%d)", len(rvText))
	}
	rvItems := w.ReviewItems()
	if len(rvItems) != nFiles {
		t.Fatalf("ReviewItems returned %d items, want %d", len(rvItems), nFiles)
	}
	for idx, ri := range rvItems {
		if ri.Off < 0 || ri.Off >= len(rvText) || !strings.Contains(rvText[ri.Off:min(len(rvText), ri.Off+120)], ri.Title) {
			t.Fatalf("ReviewItems[%d] (%s) bad offset %d", idx, ri.Title, ri.Off)
		}
	}

	// Close review tab again, simulate an agent edit (reviewDirty = true):
	// Busy() stays false and no load starts until review tab is reopened.
	loadsBefore := loads.Load()
	rvTab = w.reviewTab()
	w.closeReviewNow(h, w.whereIs(rvTab), rvTab)
	w.reviewDirty.Store(true)
	runFrame()
	if w.Busy() {
		t.Fatal("w.Busy() should be false when review tab is closed even with reviewDirty=true")
	}
	if loads.Load() != loadsBefore {
		t.Fatalf("ReviewLoad ran while review tab closed: before=%d after=%d", loadsBefore, loads.Load())
	}
	w.toReview(h)
	runFrame()
	deadline = time.Now().Add(5 * time.Second)
	for loads.Load() == loadsBefore && time.Now().Before(deadline) {
		runFrame()
		time.Sleep(2 * time.Millisecond)
	}
	if loads.Load() <= loadsBefore {
		t.Fatal("reopening review tab with reviewDirty=true did not trigger reload")
	}
}

func TestCoalescedAsyncFileReadsRebuildOncePerFrame(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainPath, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const nFiles = 10
	files := make([]*changeset.FileChange, 0, nFiles)
	for i := 0; i < nFiles; i++ {
		rel := fmt.Sprintf("f%02d.go", i)
		oldBytes := []byte(fmt.Sprintf("package p\n\nfunc F%02d() int { return 1 }\n", i))
		newBytes := []byte(fmt.Sprintf("package p\n\nfunc F%02d() int { return 2 }\n", i))
		if err := os.WriteFile(filepath.Join(dir, rel), newBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		res, _ := diffcore.Diff(context.Background(), bytetext.New(oldBytes), bytetext.New(newBytes), diffcore.Options{})
		files = append(files, &changeset.FileChange{
			Status:  changeset.Modified,
			OldPath: rel,
			NewPath: rel,
			Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldBytes, Size: int64(len(oldBytes))},
			New:     changeset.Entry{Mode: changeset.ModeFile, Data: newBytes, Size: int64(len(newBytes))},
			Changes: []changeset.Change{{Kind: changeset.KindHunk, Path: rel, Hunks: res.Hunks}},
		})
	}
	cs := &changeset.ChangeSet{
		Dir:   dir,
		Base:  changeset.Rev{Spec: "HEAD", ID: "0000000000000000000000000000000000000001", Tree: "0000000000000000000000000000000000000001", Source: changeset.SourceRepository},
		Files: files,
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	w, err := New(Config{
		Root:  dir,
		Base:  "HEAD",
		Book:  book,
		Marks: reviewdoc.NewMemStore(),
		Port:  fake.New(),
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return cs, nil, nil
		},
		Strict: true,
	}, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	s := newSurface(t, w)
	// First settle until review loads and queues all 10 async file reads.
	deadline := time.Now().Add(5 * time.Second)
	for w.rv.shown == nil && time.Now().Before(deadline) {
		s.frame()
		time.Sleep(2 * time.Millisecond)
	}
	if w.rv.shown == nil {
		t.Fatal("review did not load")
	}
	// Let all 10 background file reads complete before running the next frame,
	// so all 10 land in a single runJobs(h) and coalesce into ONE refreshCode().
	time.Sleep(50 * time.Millisecond)
	s.frame()
	s.settle()
	if w.rv.code.dirty {
		t.Fatal("rv.code.dirty still true after frame")
	}
	if len(w.rv.code.bufs.sweepAfter) != 0 {
		t.Fatalf("sweepAfter not drained: %v", w.rv.code.bufs.sweepAfter)
	}
	// Verify all 10 files are held live by the composite.
	for i := 0; i < nFiles; i++ {
		rel := fmt.Sprintf("f%02d.go", i)
		if w.tabs[rel] == nil {
			t.Fatalf("expected live tab for %s after coalesced rebuild", rel)
		}
	}
}

func TestBaseCommentOnDemandAttach(t *testing.T) {
	dir := t.TempDir()
	aPath := filepath.Join(dir, "a.go")
	if err := os.WriteFile(aPath, []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldBytes := []byte("package p\n\nfunc A() int {\n\treturn 1\n}\n")
	newBytes := []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n")
	res, _ := diffcore.Diff(context.Background(), bytetext.New(oldBytes), bytetext.New(newBytes), diffcore.Options{})
	cs := &changeset.ChangeSet{
		Dir:  dir,
		Base: changeset.Rev{Spec: "HEAD", ID: "0000000000000000000000000000000000000001", Tree: "0000000000000000000000000000000000000001", Source: changeset.SourceRepository},
		Files: []*changeset.FileChange{{
			Status:  changeset.Modified,
			OldPath: "a.go",
			NewPath: "a.go",
			Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldBytes, Size: int64(len(oldBytes))},
			New:     changeset.Entry{Mode: changeset.ModeFile, Data: newBytes, Size: int64(len(newBytes))},
			Changes: []changeset.Change{{Kind: changeset.KindHunk, Path: "a.go", Hunks: res.Hunks}},
		}},
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	w, err := New(Config{
		Root:  dir,
		Base:  "HEAD",
		Book:  book,
		Marks: reviewdoc.NewMemStore(),
		Port:  fake.New(),
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return cs, nil, nil
		},
		Strict: true,
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	s := newSurface(t, w)
	s.settle()

	if len(w.baseAttached) != 0 {
		t.Fatalf("expected 0 base files attached initially, got %d", len(w.baseAttached))
	}

	// Add a base comment directly to the Book and verify on-demand attachment places it.
	start := strings.Index(string(oldBytes), "\treturn 1\n")
	end := start + len("\treturn 1\n")
	v, err := book.AddBase("a.go", comments.BaseSelection{
		Base:  w.rv.shown.Scope,
		Label: w.rv.shown.BaseLabel(),
		Text:  string(oldBytes),
		Start: start,
		End:   end,
		Quote: "\treturn 1\n",
	}, "why remove this?", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	w.BookChanged()
	s.frame()
	got, ok := w.baseView(v.ID)
	if !ok {
		t.Fatal("base comment missing from baseView")
	}
	if got.Status != comments.Current {
		t.Fatalf("expected base comment status Current after on-demand attach, got %v", got.Status)
	}
}
