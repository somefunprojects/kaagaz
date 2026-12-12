package ui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// Workspace.Frame (ui/frame.go:177) already calls w.findSync(h) on every frame,
// and round 2 added a second w.findSync(nopHost{}) inside paintInput
// (ui/find.go:288), so every steady frame while find is open over the review
// runs reviewParts TWICE. On a 2000-file review, each recount walks all
// composite rows (~6000), allocates two ~2000-entry maps (searched, missed),
// calls Window and RemovedRuns (re-calling Window and allocating strings for
// every removed run), and walks all 2000 w.rv.shown.Items — causing steady
// per-frame heap churn (~300 KB/recount, ~672 KB/frame) and frame latency well
// above ~2 ms/frame (~3.7 ms/recount, ~7.6 ms/frame vs ~0.15 ms closed).
func TestZZXfamFind3PaintCost2000Files(t *testing.T) {
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainFile, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const nFiles = 2000
	cs := syntheticMassiveChangeSet(dir, nFiles)
	// Mark all files as Text (matching a real changeset load) so the 1936
	// past-cap files bind as real deferred paint-only copies (Doc == nil),
	// and write the first 64 files to disk so they bind as live excerpts with
	// real removed runs.
	for i, f := range cs.Files {
		f.Content = changeset.Text
		if i < 64 {
			p := filepath.Join(dir, filepath.FromSlash(f.NewPath))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, f.New.Data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	marks := reviewdoc.NewMemStore()

	w, err := New(Config{
		Root:  dir,
		Base:  "HEAD",
		Font:  testFont(),
		Book:  book,
		Marks: marks,
		Port:  fake.New(),
		ReviewLoad: func(_ context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return cs, nil, nil
		},
		Strict: true,
	}, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	w.SetWake(func() {})

	h := &testHost{}
	c := &testCanvas{}
	sh := testShaper{W: 8}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	size := port.Point{X: 1200, Y: 900}

	frame := func() {
		now = now.Add(16 * time.Millisecond)
		w.Frame(h, port.FrameInfo{Now: now, Size: size, Scale: 1}, c, sh)
	}

	// Wait for review load and sliced composite build to finish completely.
	deadline := time.Now().Add(30 * time.Second)
	for w.rv.shown == nil || w.Busy() || w.rv.loading || w.codeBuilding() {
		frame()
		if time.Now().After(deadline) {
			t.Fatalf("timed out building %d-file review: shown=%v busy=%v loading=%v building=%v",
				nFiles, w.rv.shown != nil, w.Busy(), w.rv.loading, w.codeBuilding())
		}
		time.Sleep(time.Millisecond)
	}
	w.Event(h, port.FocusEvent{Focused: true})
	w.setFocus(h, paneRight)
	for range 10 {
		frame()
	}
	if got := len(w.rv.shown.Items); got < nFiles {
		t.Fatalf("premise: expected >= %d review items, got %d", nFiles, got)
	}
	msLen := w.ReviewComposite().Len()

	measure := func(n int, fn func()) (avg time.Duration, allocs, bytes uint64) {
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		t0 := time.Now()
		for range n {
			fn()
		}
		avg = time.Since(t0) / time.Duration(n)
		runtime.ReadMemStats(&m1)
		return avg, (m1.Mallocs - m0.Mallocs) / uint64(n), (m1.TotalAlloc - m0.TotalAlloc) / uint64(n)
	}

	const N = 20
	closedDur, closedAllocs, closedBytes := measure(N, frame)

	// Open find over the review and search for a term present in live + removed lines.
	w.Run(h, CmdFind)
	frame()
	(&Driver{W: w, H: h}).Type("v15")
	for range 5 {
		frame()
	}
	if w.inp == nil || w.inp.find == nil || !w.inp.review() {
		t.Fatalf("premise: find not open over review")
	}
	count := w.FindCount()
	if count == "" {
		t.Fatalf("premise: expected non-empty count, got %q", count)
	}

	openDur, openAllocs, openBytes := measure(N, frame)
	recountDur, recountAllocs, recountBytes := measure(N, func() {
		w.findSync(nopHost{})
	})

	// Also measure with an empty query while the box is open.
	w.inp.ed.SelectRange(paneHost{h}, 0, len(w.inp.ed.Text()))
	w.Event(h, port.KeyEvent{Key: port.KeyBackspace})
	for range 5 {
		frame()
	}
	emptyRecountDur, emptyRecountAllocs, emptyRecountBytes := measure(N, func() {
		w.findSync(nopHost{})
	})

	t.Logf("2000-file review (composite rows=%d, parts=%d, count=%q):", msLen, len(w.inp.find.parts), count)
	t.Logf("  find CLOSED frame:   %v/frame, %d allocs/frame, %d B/frame", closedDur, closedAllocs, closedBytes)
	t.Logf("  find OPEN   frame:   %v/frame, %d allocs/frame, %d B/frame", openDur, openAllocs, openBytes)
	t.Logf("  recount (findSync):  %v/paint, %d allocs/paint, %d B/paint", recountDur, recountAllocs, recountBytes)
	t.Logf("  recount empty query: %v/paint, %d allocs/paint, %d B/paint", emptyRecountDur, emptyRecountAllocs, emptyRecountBytes)

	// Steady paint recount must not exceed ~2 ms per frame or do steady O(N)
	// heap allocations per frame when nothing in the review changed.
	if recountDur > 2*time.Millisecond || recountAllocs > 50 || recountBytes > 4096 {
		t.Fatalf("per-paint recount on %d-file review is too expensive: %v/paint, %d allocs/paint, %d B/paint (frame open=%v vs closed=%v; empty query=%v %d allocs %d B)",
			nFiles, recountDur, recountAllocs, recountBytes, openDur, closedDur, emptyRecountDur, emptyRecountAllocs, emptyRecountBytes)
	}
}
